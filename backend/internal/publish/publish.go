// Package publish copies the confirmed identifications from the database to the Hugging Face
// dataset: once a day, in a single commit, and only when something changed. It never writes
// votes, names of people or anything else from the database.
package publish

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Client talks to the Hugging Face dataset. The base URLs and the HTTP client are fields so
// tests can use httptest.
type Client struct {
	// APIURL is the API of the dataset, without a trailing slash.
	APIURL string
	// ResolveURL downloads the files of a revision.
	ResolveURL string
	HTTP       *http.Client
	// Token is allowed to write to the dataset. It is sent only to the commit endpoint of
	// APIURL, never along a redirect to another host, and never in an error or a log.
	Token string
	// Now is the clock for last_update. Tests fix it.
	Now func() time.Time
}

// NewClient returns a client for the dataset that can write with token. An empty token means
// publishing is off: Commit refuses to run.
func NewClient(token string) *Client {
	return &Client{
		APIURL:     "https://huggingface.co/api/datasets/setrsoft/climbing-holds",
		ResolveURL: "https://huggingface.co/datasets/setrsoft/climbing-holds/resolve",
		HTTP:       &http.Client{Timeout: 30 * time.Second},
		Token:      token,
		Now:        time.Now,
	}
}

var errNotFound = errors.New("not found")

const maxResponseBytes = 32 << 20 // train.jsonl grows with every hold

// get reads one URL. Error messages name the URL and the status, never a response body: a broken
// server could echo the token back.
func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("GET %s: %w", url, errNotFound)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("GET %s: response is too large", url)
	}
	return body, nil
}

// revision returns the newest sha of the main branch, so all files of a run belong together.
func (c *Client) revision(ctx context.Context) (string, error) {
	body, err := c.get(ctx, c.APIURL+"/revision/main")
	if err != nil {
		return "", err
	}
	var r struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("invalid revision answer: %w", err)
	}
	if r.SHA == "" {
		return "", errors.New("revision answer has no sha")
	}
	return r.SHA, nil
}

// file reads one file of the dataset at a revision.
func (c *Client) file(ctx context.Context, sha, path string) ([]byte, error) {
	return c.get(ctx, c.ResolveURL+"/"+sha+"/"+path)
}

// Change is what publishing would write to the dataset. Build fills it and never writes
// anything; Commit is the only function that writes, so a preview cannot commit by construction.
type Change struct {
	SHA   string   // the revision the files were read at, the parent of the commit
	Files []File   // train.jsonl and the metadata.json of every changed hold
	Holds []int64  // the ids of the changed holds
	Diffs []string // one line per changed value: "0000000004 manufacturer: FlatHold -> ArtLine"
}

// File is one file of the dataset with its new content.
type File struct {
	Path    string
	Content []byte
}

// hold holds the four values of a hold and its id. A nil value means unknown.
type hold struct {
	ID           int64   `json:"id"`
	Manufacturer *string `json:"manufacturer"`
	Model        *string `json:"model"`
	Type         *string `json:"type"`
	Size         *string `json:"size"`
}

// value is one of the four values as the dataset writes it.
type value struct{ field, text string }

func (h hold) values() [4]value {
	return [4]value{
		{"manufacturer", known(h.Manufacturer)},
		{"model", known(h.Model)},
		{"type", known(h.Type)},
		{"size", known(h.Size)},
	}
}

// known returns "unknown" for every way to say so: NULL in the database, and null, "" or
// "unknown" in any case in the dataset.
func known(s *string) string {
	if s == nil || strings.TrimSpace(*s) == "" || strings.EqualFold(strings.TrimSpace(*s), "unknown") {
		return "unknown"
	}
	return *s
}

// Build reads the confirmed identifications and the dataset and works out what publishing would
// change. It writes nothing. When nothing differs, the change has no holds.
func Build(ctx context.Context, pool *pgxpool.Pool, client *Client, log *slog.Logger) (*Change, error) {
	sha, err := client.revision(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the revision: %w", err)
	}
	train, err := client.file(ctx, sha, "train.jsonl")
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `SELECT hold_id, manufacturer, model, type, size FROM identification ORDER BY hold_id`)
	if err != nil {
		return nil, err
	}
	identifications, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hold])
	if err != nil {
		return nil, err
	}

	lines := bytes.Split(train, []byte("\n"))
	published := map[int64]hold{}
	lineOf := map[int64]int{}
	for i, line := range lines {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var h hold
		if err := json.Unmarshal(line, &h); err != nil {
			return nil, fmt.Errorf("invalid line %d in train.jsonl: %w", i+1, err)
		}
		if _, exists := lineOf[h.ID]; exists || h.ID <= 0 {
			return nil, fmt.Errorf("invalid or duplicate hold id %d in train.jsonl", h.ID)
		}
		published[h.ID] = h
		lineOf[h.ID] = i
	}

	change := &Change{SHA: sha}
	now := client.Now().Unix()
	for _, confirmed := range identifications {
		line, ok := lineOf[confirmed.ID]
		if !ok {
			log.WarnContext(ctx, "identified hold is not in train.jsonl, skipped", "hold_id", confirmed.ID)
			continue
		}
		old, values := published[confirmed.ID].values(), confirmed.values()
		if old == values {
			continue
		}
		path := fmt.Sprintf("%010d/metadata.json", confirmed.ID)
		metadata, err := client.file(ctx, sha, path)
		if errors.Is(err, errNotFound) { // one incomplete hold must not stop all others
			log.WarnContext(ctx, "identified hold has no metadata.json, skipped", "hold_id", confirmed.ID)
			continue
		}
		if err != nil {
			return nil, err
		}
		if metadata, err = update(metadata, values, now); err != nil {
			return nil, fmt.Errorf("edit %s: %w", path, err)
		}
		if lines[line], err = update(lines[line], values, now); err != nil {
			return nil, fmt.Errorf("edit line %d of train.jsonl: %w", line+1, err)
		}
		for i, v := range values {
			if v != old[i] {
				change.Diffs = append(change.Diffs, fmt.Sprintf("%010d %s: %s -> %s", confirmed.ID, v.field, old[i].text, v.text))
			}
		}
		change.Holds = append(change.Holds, confirmed.ID)
		change.Files = append(change.Files, File{Path: path, Content: metadata})
	}
	if len(change.Holds) > 0 {
		change.Files = append(change.Files, File{Path: "train.jsonl", Content: bytes.Join(lines, []byte("\n"))})
	}
	return change, nil
}

// update writes all four values, so metadata.json and train.jsonl also agree when they did not before.
func update(object []byte, values [4]value, now int64) ([]byte, error) {
	var err error
	for _, v := range values {
		if object, err = set(object, v.field, v.text); err != nil {
			return nil, err
		}
	}
	return set(object, "last_update", now)
}

// One line of the commit request body: {"key":"header"|"file","value":{...}}.
type commitLine struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

type commitHeader struct {
	Summary      string `json:"summary"`
	Description  string `json:"description"`
	ParentCommit string `json:"parentCommit"`
}

type commitFile struct {
	Content  string `json:"content"`
	Path     string `json:"path"`
	Encoding string `json:"encoding"`
}

// Commit writes the change to the dataset in one commit and returns its address. It
// refuses to run without a token or without changes. The token is sent only to the commit
// endpoint: a redirect to another host is refused, and error messages never contain the token or
// a response body.
func (c *Client) Commit(ctx context.Context, change *Change) (string, error) {
	if c.Token == "" {
		return "", errors.New("publishing is off: HF_PUBLISH_TOKEN is not set")
	}
	if len(change.Holds) == 0 {
		return "", errors.New("nothing to commit")
	}
	ids := make([]string, len(change.Holds))
	for i, id := range change.Holds {
		ids[i] = fmt.Sprintf("%010d", id)
	}
	summary := fmt.Sprintf("Update %d identified holds", len(change.Holds))
	if len(change.Holds) == 1 {
		summary = "Update 1 identified hold"
	}

	var body bytes.Buffer
	write := func(key string, value any) error {
		line, err := json.Marshal(commitLine{Key: key, Value: value})
		if err != nil {
			return err
		}
		body.Write(line)
		body.WriteByte('\n')
		return nil
	}
	if err := write("header", commitHeader{
		Summary:      summary,
		Description:  "Holds: " + strings.Join(ids, ", "),
		ParentCommit: change.SHA,
	}); err != nil {
		return "", err
	}
	for _, f := range change.Files {
		if err := write("file", commitFile{
			Content:  base64.StdEncoding.EncodeToString(f.Content),
			Path:     f.Path,
			Encoding: "base64",
		}); err != nil {
			return "", err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIURL+"/commit/main", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/x-ndjson")
	// A redirect to another host is refused, so the token can never leak along one.
	httpClient := *c.HTTP
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("refusing a redirect to another host")
		}
		return nil
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("commit: %s", res.Status)
	}
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return "", err
	}
	var out struct {
		CommitURL string `json:"commitUrl"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		return "", fmt.Errorf("invalid commit answer: %w", err)
	}
	return out.CommitURL, nil
}

// Publish copies the confirmed identifications to the dataset and returns how many holds
// changed. When nothing differs it writes nothing.
func Publish(ctx context.Context, pool *pgxpool.Pool, client *Client, log *slog.Logger) (int, error) {
	change, err := Build(ctx, pool, client, log)
	if err != nil {
		return 0, err
	}
	if len(change.Holds) == 0 {
		log.InfoContext(ctx, "nothing to publish")
		return 0, nil
	}
	commitURL, err := client.Commit(ctx, change)
	if err != nil {
		return 0, err
	}
	log.InfoContext(ctx, "published identifications", "holds", len(change.Holds), "commit", commitURL)
	return len(change.Holds), nil
}

// Run publishes the confirmed identifications every day at 03:00 UTC, in the background. The
// first run is at the next 03:00, never at the start of the server. After a failure it logs the
// error and tries again after one hour. It stops when ctx is cancelled.
func Run(ctx context.Context, pool *pgxpool.Pool, client *Client, log *slog.Logger) {
	delay := time.Until(nextRun(time.Now()))
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if _, err := Publish(ctx, pool, client, log); ctx.Err() != nil {
			return
		} else if err != nil {
			log.ErrorContext(ctx, "publish failed", "error", err)
			delay = time.Hour
		} else {
			delay = time.Until(nextRun(time.Now()))
		}
	}
}

// nextRun returns the next 03:00 UTC after now.
func nextRun(now time.Time) time.Time {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	if now.Before(today) {
		return today
	}
	return today.Add(24 * time.Hour)
}
