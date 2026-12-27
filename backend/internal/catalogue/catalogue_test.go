package catalogue

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/database"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
)

// newFakeDataset returns a client that serves the given files from an httptest server.
// The key is "<revision>/<path>", for example "main/train.jsonl".
func newFakeDataset(t *testing.T, files map[string]string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The path is /<revision>/<path>; strip the leading slash.
		key := r.URL.Path[1:]
		content, ok := files[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(server.Close)
	return &Client{BaseURL: server.URL, HTTP: server.Client()}
}

const testGlobalIndex = `{
	"allowed_references": {
		"manufacturers": ["Flathold", "Aix"],
		"hold_types": ["jug", "crimp", "unknown"]
	}
}`

func TestSync(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	client := newFakeDataset(t, map[string]string{
		"main/train.jsonl": `{"id":1,"hold_id":"0000000001","manufacturer":"unknown","model":"unknown","type":"volume"}
{"id":2,"hold_id":"0000000002","manufacturer":"flathold","model":"Grip","type":"jug"}`,
		"main/meta/global_index.json": testGlobalIndex,
	})

	if err := Sync(ctx, pool, client); err != nil {
		t.Fatal(err)
	}

	holds, manufacturers, holdTypes, err := Read(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(holds) != 2 {
		t.Errorf("got %d holds, want 2", len(holds))
	}
	if len(manufacturers) != 2 || manufacturers[0] != "Aix" || manufacturers[1] != "Flathold" {
		t.Errorf("manufacturers = %v, want [Aix Flathold] (sorted, case-insensitive)", manufacturers)
	}
	if len(holdTypes) != 2 || holdTypes[0] != "crimp" || holdTypes[1] != "jug" {
		t.Errorf("hold_types = %v, want [crimp jug] ('unknown' is not stored)", holdTypes)
	}

	// A second sync with a changed hold and one hold removed upstream.
	client = newFakeDataset(t, map[string]string{
		"main/train.jsonl":            `{"id":1,"hold_id":"0000000001","manufacturer":"Aix","model":"Grip","type":"jug"}`,
		"main/meta/global_index.json": testGlobalIndex,
	})
	if err := Sync(ctx, pool, client); err != nil {
		t.Fatal(err)
	}
	holds, _, _, err = Read(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(holds) != 1 {
		t.Errorf("got %d holds after removing one upstream, want 1 (Read returns only the newest sync)", len(holds))
	}
	var metadata map[string]any
	if err := json.Unmarshal(holds[0], &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["manufacturer"] != "Aix" {
		t.Errorf("hold 1 manufacturer = %v, want Aix (updated)", metadata["manufacturer"])
	}
	// Hold 2 is still in the table, because votes may refer to it.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM hold`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("got %d holds in the table, want 2 (holds are never deleted)", count)
	}
}

func TestSyncInvalidDataLeavesDatabaseUnchanged(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	good := newFakeDataset(t, map[string]string{
		"main/train.jsonl":            `{"id":1,"hold_id":"0000000001","manufacturer":"Flathold"}`,
		"main/meta/global_index.json": testGlobalIndex,
	})
	if err := Sync(ctx, pool, good); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name  string
		train string
	}{
		{"invalid json", `{"id":1`},
		{"duplicate id", "{\"id\":1}\n{\"id\":1}"},
		{"non-positive id", `{"id":0}`},
		{"empty", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := newFakeDataset(t, map[string]string{
				"main/train.jsonl":            tt.train,
				"main/meta/global_index.json": testGlobalIndex,
			})
			if err := Sync(ctx, pool, client); err == nil {
				t.Error("sync succeeded, want an error")
			}
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM hold`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 1 {
				t.Errorf("got %d holds, want 1 (database unchanged)", count)
			}
		})
	}
}

func TestReadNeverSynced(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	holds, manufacturers, holdTypes, err := Read(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if holds == nil || manufacturers == nil || holdTypes == nil {
		t.Error("Read returned nil slices, want empty non-nil slices")
	}
	if len(holds) != 0 {
		t.Errorf("got %d holds, want 0", len(holds))
	}
}

func TestImportVotes(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES (1, '{"id":1}'), (2, '{"id":2}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ('Flathold')`); err != nil {
		t.Fatal(err)
	}

	client := newFakeDataset(t, map[string]string{
		// Format (a): a list. "flathold" must become "Flathold", "unknown" becomes null.
		"main/0000000001/votes.json": `[
			{"hold_id":"0000000001","hold_manufacturer":"flathold","hold_model":"unknown","hold_3d_file_rating":3,"vote_datetime":"2026-03-12T06:58:33.021Z","anonymous":true,"voter_fingerprint":"ip:should-not-be-stored"},
			{"hold_id":"0000000001","hold_manufacturer":"unknown","hold_model":"","vote_datetime":"2026-03-12T07:00:00Z"}
		]`,
		// The same vote on staging: imported only once.
		"staging/0000000001/votes.json": `[
			{"hold_id":"0000000001","hold_manufacturer":"Flathold","hold_model":null,"hold_3d_file_rating":3,"vote_datetime":"2026-03-12T06:58:33.021Z"}
		]`,
		// Format (b): an object keyed by user name. The keys are never stored.
		"main/0000000002/votes.json": `{
			"some-user": {"manufacturer":"Aix","model":"unknown","type":"volume","size":"","timestamp":1777815614337}
		}`,
	})

	count, err := ImportVotes(ctx, pool, client)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("imported %d votes, want 2 (duplicate between revisions imported once, empty vote skipped)", count)
	}

	rows, err := pool.Query(ctx, `SELECT hold_id, manufacturer, model, type, size, file_rating, imported, created_at FROM vote ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var holdID int64
		var manufacturer, model, holdType, size *string
		var rating *int16
		var imported bool
		var createdAt time.Time
		if err := rows.Scan(&holdID, &manufacturer, &model, &holdType, &size, &rating, &imported, &createdAt); err != nil {
			t.Fatal(err)
		}
		if !imported {
			t.Error("vote imported = false, want true")
		}
		got = append(got, formatVote(holdID, manufacturer, model, holdType, size, rating, createdAt))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"hold=1 manufacturer=Flathold model=<nil> type=<nil> size=<nil> rating=3 at=2026-03-12T06:58:33.021Z",
		"hold=2 manufacturer=Aix model=<nil> type=volume size=<nil> rating=<nil> at=2026-05-03T13:40:14.337Z",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d votes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("vote %d:\n got  %s\n want %s", i, got[i], want[i])
		}
	}

	// Run again: the same votes are imported, not duplicated.
	count, err = ImportVotes(ctx, pool, client)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("second run imported %d votes, want 2", count)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("got %d votes after running twice, want 2", count)
	}
}

func TestImportVotesOwnVotesUntouched(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES (1, '{"id":1}')`); err != nil {
		t.Fatal(err)
	}
	// A vote of a new visitor, not from the old website.
	var visitorID int64
	if err := pool.QueryRow(ctx, `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, []byte("own-vote-test")).Scan(&visitorID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, imported, visitor_id) VALUES (1, 'OwnBrand', false, $1)`, visitorID); err != nil {
		t.Fatal(err)
	}

	client := newFakeDataset(t, map[string]string{
		"main/0000000001/votes.json": `[]`,
	})
	if _, err := ImportVotes(ctx, pool, client); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote WHERE imported = false`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("got %d own votes, want 1 (own votes are never touched)", count)
	}
}

func TestImportVotesBrokenFileChangesNothing(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES (1, '{"id":1}'), (2, '{"id":2}')`); err != nil {
		t.Fatal(err)
	}

	client := newFakeDataset(t, map[string]string{
		"main/0000000001/votes.json": `[{"hold_manufacturer":"Aix","vote_datetime":"2026-03-12T06:58:33Z"}]`,
		"main/0000000002/votes.json": `not json at all`,
	})
	if _, err := ImportVotes(ctx, pool, client); err == nil {
		t.Fatal("import succeeded, want an error")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("got %d votes, want 0 (nothing changes when a file is broken)", count)
	}
}

func formatVote(holdID int64, manufacturer, model, holdType, size *string, rating *int16, createdAt time.Time) string {
	format := func(s *string) string {
		if s == nil {
			return "<nil>"
		}
		return *s
	}
	formatRating := func(r *int16) string {
		if r == nil {
			return "<nil>"
		}
		return fmt.Sprintf("%d", *r)
	}
	return fmt.Sprintf("hold=%d manufacturer=%s model=%s type=%s size=%s rating=%s at=%s",
		holdID, format(manufacturer), format(model), format(holdType), format(size), formatRating(rating),
		createdAt.UTC().Format(time.RFC3339Nano))
}
