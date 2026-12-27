package publish

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
)

// fakeDataset is a fake Hugging Face API. It serves the files of one revision and records every
// commit, so a test can check the exact bytes that would be written.
type fakeDataset struct {
	server       *httptest.Server
	sha          string
	files        map[string]string // path -> content
	broken       map[string]bool   // paths that fail to read
	commitStatus int
	commits      []recordedCommit
}

type recordedCommit struct {
	header http.Header
	body   string
}

func newFakeDataset(t *testing.T) *fakeDataset {
	t.Helper()
	f := &fakeDataset{
		sha:          "abc123",
		files:        map[string]string{},
		broken:       map[string]bool{},
		commitStatus: http.StatusOK,
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/datasets/setrsoft/climbing-holds/revision/main":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"sha":%q}`, f.sha)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/datasets/setrsoft/climbing-holds/resolve/"):
			path := strings.TrimPrefix(r.URL.Path, "/datasets/setrsoft/climbing-holds/resolve/"+f.sha+"/")
			if f.broken[path] {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			content, ok := f.files[path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(content))
		case r.Method == http.MethodPost && r.URL.Path == "/api/datasets/setrsoft/climbing-holds/commit/main":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			f.commits = append(f.commits, recordedCommit{header: r.Header.Clone(), body: string(body)})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.commitStatus)
			if f.commitStatus == http.StatusOK {
				_, _ = fmt.Fprint(w, `{"commitOid":"def456","commitUrl":"https://huggingface.co/datasets/setrsoft/climbing-holds/commit/def456"}`)
			} else {
				// Echo the token the test client sends: an error must never contain it.
				_, _ = fmt.Fprint(w, "Bearer test-token")
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

// client returns a client for the fake, with a fixed clock.
func (f *fakeDataset) client(token string) *Client {
	return &Client{
		APIURL:     f.server.URL + "/api/datasets/setrsoft/climbing-holds",
		ResolveURL: f.server.URL + "/datasets/setrsoft/climbing-holds/resolve",
		HTTP:       f.server.Client(),
		Token:      token,
		Now:        func() time.Time { return time.Unix(1777815614, 0).UTC() },
	}
}

// testLog returns a logger that writes to a buffer, to check what is logged.
func testLog(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, nil))
}

// setupDatabase creates a test database with the holds and identifications of the test.
func setupDatabase(t *testing.T, holds []int64, identifications string) *pgxpool.Pool {
	t.Helper()
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, id := range holds {
		if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES ($1, '{}')`, id); err != nil {
			t.Fatal(err)
		}
	}
	if identifications != "" {
		if _, err := pool.Exec(ctx, identifications); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

// commitFiles decodes the file lines of a recorded commit: path -> content.
func commitFiles(t *testing.T, commit recordedCommit) (header map[string]any, files map[string]string) {
	t.Helper()
	header = map[string]any{}
	files = map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(commit.body, "\n"), "\n") {
		var msg struct {
			Key   string `json:"key"`
			Value struct {
				Summary      string `json:"summary"`
				Description  string `json:"description"`
				ParentCommit string `json:"parentCommit"`
				Content      string `json:"content"`
				Path         string `json:"path"`
				Encoding     string `json:"encoding"`
			} `json:"value"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatal(err)
		}
		switch msg.Key {
		case "header":
			header["summary"] = msg.Value.Summary
			header["description"] = msg.Value.Description
			header["parentCommit"] = msg.Value.ParentCommit
		case "file":
			if msg.Value.Encoding != "base64" {
				t.Errorf("file %s encoding = %q, want base64", msg.Value.Path, msg.Value.Encoding)
			}
			raw, err := base64.StdEncoding.DecodeString(msg.Value.Content)
			if err != nil {
				t.Fatal(err)
			}
			files[msg.Value.Path] = string(raw)
		default:
			t.Errorf("unknown commit line key %q", msg.Key)
		}
	}
	return header, files
}

func TestPublish(t *testing.T) {
	pool := setupDatabase(t, []int64{1, 2}, `INSERT INTO identification (hold_id, manufacturer, model, type, size)
		VALUES (1, NULL, 'ArtLine', NULL, NULL)`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.files["train.jsonl"] = `{"id":1,"hold_id":"0000000001","manufacturer":"unknown","model":"unknown","type":"volume","size":"unknown","note":"a&b é"}
{"id":2,"hold_id":"0000000002","manufacturer":"Flathold","model":"Grip","type":"jug","size":"small"}
`
	// The brand differs from train.jsonl here: both files get all four values.
	fake.files["0000000001/metadata.json"] = `{
  "id": 1,
  "manufacturer": "FlatHold",
  "model": "unknown",
  "type": "volume",
  "size": "unknown",
  "last_update": 1700000000,
  "note": "a&b é"
}
`
	// Hold 2 has no identification and no metadata.json: it is never read or changed.

	var logBuf bytes.Buffer
	n, err := Publish(ctx, pool, fake.client("test-token"), testLog(&logBuf))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("changed %d holds, want 1", n)
	}
	if len(fake.commits) != 1 {
		t.Fatalf("got %d commits, want 1", len(fake.commits))
	}
	commit := fake.commits[0]
	if got := commit.header.Get("Authorization"); got != "Bearer test-token" {
		t.Errorf("Authorization = %q", got)
	}
	if got := commit.header.Get("Content-Type"); got != "application/x-ndjson" {
		t.Errorf("Content-Type = %q", got)
	}

	header, files := commitFiles(t, commit)
	if header["summary"] != "Update 1 identified hold" {
		t.Errorf("summary = %v", header["summary"])
	}
	if !strings.Contains(header["description"].(string), "0000000001") {
		t.Errorf("description = %v, want it to list the hold id", header["description"])
	}
	if header["parentCommit"] != "abc123" {
		t.Errorf("parentCommit = %v, want the sha the files were read at", header["parentCommit"])
	}
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2 (train.jsonl and one metadata.json)", len(files))
	}

	// Exact bytes: only the changed values and last_update change. NULL becomes "unknown", the
	// other line, the unknown key "note" and its & and é stay byte for byte the same.
	wantTrain := `{"id":1,"hold_id":"0000000001","manufacturer":"unknown","model":"ArtLine","type":"unknown","size":"unknown","note":"a&b é","last_update":1777815614}
{"id":2,"hold_id":"0000000002","manufacturer":"Flathold","model":"Grip","type":"jug","size":"small"}
`
	if files["train.jsonl"] != wantTrain {
		t.Errorf("train.jsonl:\n got %q\nwant %q", files["train.jsonl"], wantTrain)
	}
	wantMeta := `{
  "id": 1,
  "manufacturer": "unknown",
  "model": "ArtLine",
  "type": "unknown",
  "size": "unknown",
  "last_update": 1777815614,
  "note": "a&b é"
}
`
	if files["0000000001/metadata.json"] != wantMeta {
		t.Errorf("metadata.json:\n got %q\nwant %q", files["0000000001/metadata.json"], wantMeta)
	}

	if strings.Contains(logBuf.String(), "test-token") {
		t.Error("the token appears in the logs")
	}
}

func TestPublishNothingToPublish(t *testing.T) {
	// The identification matches the line: NULL is "unknown", a missing key is unknown too.
	pool := setupDatabase(t, []int64{1}, `INSERT INTO identification (hold_id, manufacturer, model, type, size)
		VALUES (1, NULL, 'Grip', 'jug', NULL)`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.files["train.jsonl"] = `{"id":1,"manufacturer":"unknown","model":"Grip","type":"jug"}` + "\n"
	// No metadata.json: it must not be read when nothing differs.

	var logBuf bytes.Buffer
	n, err := Publish(ctx, pool, fake.client("test-token"), testLog(&logBuf))
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("changed %d holds, want 0", n)
	}
	if len(fake.commits) != 0 {
		t.Error("a commit was sent, want no POST")
	}
	if !strings.Contains(logBuf.String(), "nothing to publish") {
		t.Errorf("logs = %q, want \"nothing to publish\"", logBuf.String())
	}
}

// Hold 99 is not in train.jsonl and hold 1 has no metadata.json. Both are skipped, hold 2 is published.
func TestPublishSkipsIncompleteHolds(t *testing.T) {
	pool := setupDatabase(t, []int64{1, 2, 99}, `INSERT INTO identification (hold_id, manufacturer)
		VALUES (1, 'ArtLine'), (2, 'ArtLine'), (99, 'ArtLine')`)
	fake := newFakeDataset(t)
	line1 := `{"id":1,"manufacturer":"unknown"}` + "\n"
	fake.files["train.jsonl"] = line1 + `{"id":2,"manufacturer":"unknown"}` + "\n"
	fake.files["0000000002/metadata.json"] = `{"manufacturer":"unknown"}`

	var logBuf bytes.Buffer
	n, err := Publish(t.Context(), pool, fake.client("test-token"), testLog(&logBuf))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(fake.commits) != 1 {
		t.Fatalf("changed %d holds in %d commits, want 1 in 1", n, len(fake.commits))
	}
	_, files := commitFiles(t, fake.commits[0])
	if len(files) != 2 || !strings.HasPrefix(files["train.jsonl"], line1) {
		t.Errorf("files = %q, want hold 1 unchanged", files)
	}
	for _, want := range []string{"not in train.jsonl, skipped\" hold_id=99", "no metadata.json, skipped\" hold_id=1"} {
		if !strings.Contains(logBuf.String(), want) {
			t.Errorf("logs = %q, want %q", logBuf.String(), want)
		}
	}
}

func TestPublishSeveralChanges(t *testing.T) {
	pool := setupDatabase(t, []int64{1}, `INSERT INTO identification (hold_id, manufacturer, model, type, size)
		VALUES (1, 'Flathold', 'Grip', 'jug', 'small')`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.files["train.jsonl"] = `{"id":1,"manufacturer":"unknown","model":"unknown","type":"unknown","size":"unknown"}` + "\n"
	fake.files["0000000001/metadata.json"] = `{"manufacturer":"unknown","model":"","type":null}`

	change, err := Build(ctx, pool, fake.client("test-token"), testLog(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Diffs) != 4 {
		t.Fatalf("got %d diffs, want 4 (one per value)", len(change.Diffs))
	}
	for i, want := range []string{
		"0000000001 manufacturer: unknown -> Flathold",
		"0000000001 model: unknown -> Grip",
		"0000000001 type: unknown -> jug",
		"0000000001 size: unknown -> small",
	} {
		if change.Diffs[i] != want {
			t.Errorf("diff %d = %q, want %q", i, change.Diffs[i], want)
		}
	}
	if len(fake.commits) != 0 {
		t.Error("Build sent a commit, want no POST (the preview cannot commit)")
	}

	if _, err := Publish(ctx, pool, fake.client("test-token"), testLog(&bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	if len(fake.commits) != 1 {
		t.Fatalf("got %d commits, want 1", len(fake.commits))
	}
	header, files := commitFiles(t, fake.commits[0])
	if header["summary"] != "Update 1 identified hold" {
		t.Errorf("summary = %v", header["summary"])
	}
	wantLine := `{"id":1,"manufacturer":"Flathold","model":"Grip","type":"jug","size":"small","last_update":1777815614}` + "\n"
	if files["train.jsonl"] != wantLine {
		t.Errorf("train.jsonl:\n got %q\nwant %q", files["train.jsonl"], wantLine)
	}
	wantMeta := `{"manufacturer":"Flathold","model":"Grip","type":"jug","size":"small","last_update":1777815614}`
	if files["0000000001/metadata.json"] != wantMeta {
		t.Errorf("metadata.json:\n got %q\nwant %q", files["0000000001/metadata.json"], wantMeta)
	}
}

func TestPublishRefusedCommit(t *testing.T) {
	pool := setupDatabase(t, []int64{1}, `INSERT INTO identification (hold_id, manufacturer)
		VALUES (1, 'ArtLine')`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.commitStatus = http.StatusPreconditionFailed // the branch moved in the meantime
	fake.files["train.jsonl"] = `{"id":1,"manufacturer":"unknown"}` + "\n"
	fake.files["0000000001/metadata.json"] = "{\n  \"manufacturer\": \"unknown\"\n}\n"

	_, err := Publish(ctx, pool, fake.client("test-token"), testLog(&bytes.Buffer{}))
	if err == nil {
		t.Fatal("publish succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "412") {
		t.Errorf("error = %q, want it to name the status", err)
	}
	// The fake echoes the token in the response body: it must not end up in the error.
	if strings.Contains(err.Error(), "test-token") {
		t.Errorf("the token appears in the error: %q", err)
	}
}

func TestPublishReadFailure(t *testing.T) {
	pool := setupDatabase(t, []int64{1}, `INSERT INTO identification (hold_id, manufacturer)
		VALUES (1, 'ArtLine')`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.files["train.jsonl"] = `{"id":1,"manufacturer":"unknown"}` + "\n"
	fake.broken["0000000001/metadata.json"] = true

	if _, err := Publish(ctx, pool, fake.client("test-token"), testLog(&bytes.Buffer{})); err == nil {
		t.Fatal("publish succeeded, want an error")
	}
	if len(fake.commits) != 0 {
		t.Error("a commit was sent, want no POST when a read fails")
	}
}

func TestPublishWithoutToken(t *testing.T) {
	pool := setupDatabase(t, []int64{1}, `INSERT INTO identification (hold_id, manufacturer)
		VALUES (1, 'ArtLine')`)
	ctx := t.Context()

	fake := newFakeDataset(t)
	fake.files["train.jsonl"] = `{"id":1,"manufacturer":"unknown"}` + "\n"
	fake.files["0000000001/metadata.json"] = "{\n  \"manufacturer\": \"unknown\"\n}\n"

	if _, err := Publish(ctx, pool, fake.client(""), testLog(&bytes.Buffer{})); err == nil {
		t.Fatal("publish succeeded without a token, want an error")
	}
	if len(fake.commits) != 0 {
		t.Error("a commit was sent without a token, want no POST")
	}
}

func TestNextRun(t *testing.T) {
	utc := time.UTC
	for _, tt := range []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"before 03:00", time.Date(2026, 3, 12, 2, 59, 0, 0, utc), time.Date(2026, 3, 12, 3, 0, 0, 0, utc)},
		{"at 03:00", time.Date(2026, 3, 12, 3, 0, 0, 0, utc), time.Date(2026, 3, 13, 3, 0, 0, 0, utc)},
		{"after 03:00", time.Date(2026, 3, 12, 15, 30, 0, 0, utc), time.Date(2026, 3, 13, 3, 0, 0, 0, utc)},
		{"before midnight", time.Date(2026, 3, 12, 0, 0, 0, 0, utc), time.Date(2026, 3, 12, 3, 0, 0, 0, utc)},
		// 03:30 in +02:00 is 01:30 UTC: still before 03:00 UTC.
		{"other timezone", time.Date(2026, 3, 12, 3, 30, 0, 0, time.FixedZone("CET", 2*60*60)), time.Date(2026, 3, 12, 3, 0, 0, 0, utc)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextRun(tt.now); !got.Equal(tt.want) {
				t.Errorf("nextRun(%s) = %s, want %s", tt.now, got, tt.want)
			}
		})
	}
}
