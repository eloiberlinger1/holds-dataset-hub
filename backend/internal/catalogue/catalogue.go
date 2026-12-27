// Package catalogue copies the holds and the old votes from the Hugging Face dataset into
// Postgres, and reads them back for the API. The dataset is only ever read, never written.
package catalogue

import (
	"bytes"
	"context"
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

// Client reads files from the Hugging Face dataset. BaseURL and HTTP are fields so tests can
// use httptest.
type Client struct {
	// BaseURL is the resolve URL of the dataset, without a trailing slash.
	BaseURL string
	HTTP    *http.Client
}

// NewClient returns a client for the public dataset.
func NewClient() *Client {
	return &Client{
		BaseURL: "https://huggingface.co/datasets/setrsoft/climbing-holds/resolve",
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// ErrNotFound is returned when the dataset has no such file. It is not an error for votes:
// a hold without votes.json simply has no votes.
var ErrNotFound = errors.New("not found in the dataset")

const maxFileBytes = 32 << 20 // train.jsonl grows with every hold

func (c *Client) get(ctx context.Context, revision, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/"+revision+"/"+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", path, res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFileBytes {
		return nil, fmt.Errorf("GET %s: response is too large", path)
	}
	return body, nil
}

// hold is one line of train.jsonl. metadata is the whole line, as stored in the database.
type hold struct {
	id           int64
	metadata     json.RawMessage
	manufacturer *string
}

// Sync downloads train.jsonl and meta/global_index.json from the dataset and copies them into
// the database in one transaction. A failure leaves the database unchanged. Holds are never
// deleted, because votes refer to them: a hold that is gone from the dataset keeps an older
// synced_at, and Read returns only the holds of the newest sync.
func Sync(ctx context.Context, pool *pgxpool.Pool, client *Client) error {
	train, err := client.get(ctx, "main", "train.jsonl")
	if err != nil {
		return fmt.Errorf("download train.jsonl: %w", err)
	}
	meta, err := client.get(ctx, "main", "meta/global_index.json")
	if err != nil {
		return fmt.Errorf("download meta/global_index.json: %w", err)
	}
	holds, err := parseTrain(train)
	if err != nil {
		return err
	}
	references, err := parseGlobalIndex(meta)
	if err != nil {
		return err
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, h := range holds {
		if _, err := tx.Exec(ctx, `INSERT INTO hold (id, metadata, synced_at) VALUES ($1, $2, now())
			ON CONFLICT (id) DO UPDATE SET metadata = $2, synced_at = now()`, h.id, h.metadata); err != nil {
			return err
		}
	}

	// Manufacturers come from the allowed references first, then from the holds. "unknown",
	// "" and null are not values and are never stored.
	seen := map[string]bool{}
	addManufacturer := func(name string) error {
		name = cleanValue(&name)
		if name == "" || seen[strings.ToLower(name)] {
			return nil
		}
		seen[strings.ToLower(name)] = true
		_, err := tx.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ($1) ON CONFLICT DO NOTHING`, name)
		return err
	}
	for _, name := range references.AllowedReferences.Manufacturers {
		if err := addManufacturer(name); err != nil {
			return err
		}
	}
	for _, h := range holds {
		if h.manufacturer != nil {
			if err := addManufacturer(*h.manufacturer); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM hold_type`); err != nil {
		return err
	}
	typesSeen := map[string]bool{}
	for _, name := range references.AllowedReferences.HoldTypes {
		name = cleanValue(&name)
		if name == "" || typesSeen[strings.ToLower(name)] {
			continue
		}
		typesSeen[strings.ToLower(name)] = true
		if _, err := tx.Exec(ctx, `INSERT INTO hold_type (name) VALUES ($1)`, name); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// Run syncs the catalogue at once and then every 10 minutes. After a failure it logs the error
// and tries again after 1 minute. It stops when ctx is cancelled; a failure never stops it, so
// the server answers requests even when Hugging Face is down.
func Run(ctx context.Context, pool *pgxpool.Pool, client *Client, log *slog.Logger) {
	delay := time.Duration(0)
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err := Sync(ctx, pool, client); ctx.Err() != nil {
			return
		} else if err != nil {
			log.ErrorContext(ctx, "catalogue sync failed", "error", err)
			delay = time.Minute
		} else {
			delay = 10 * time.Minute
		}
	}
}

// Read returns the holds of the newest sync (their metadata as raw JSON, ordered by id), the
// manufacturers sorted without regard to case, and the hold types. The slices are never nil.
// The values that a maintainer confirmed replace those of the dataset.
func Read(ctx context.Context, pool *pgxpool.Pool) (holds []json.RawMessage, manufacturers []string, holdTypes []string, err error) {
	holds, err = column[json.RawMessage](ctx, pool, `SELECT CASE WHEN i.hold_id IS NULL THEN h.metadata
			ELSE h.metadata || jsonb_build_object(
				'manufacturer', coalesce(i.manufacturer, 'unknown'), 'model', coalesce(i.model, 'unknown'),
				'type', coalesce(i.type, 'unknown'), 'size', coalesce(i.size, 'unknown')) END
		FROM hold h LEFT JOIN identification i ON i.hold_id = h.id
		WHERE h.synced_at = (SELECT max(synced_at) FROM hold) ORDER BY h.id`)
	if err != nil {
		return nil, nil, nil, err
	}
	manufacturers, err = column[string](ctx, pool, `SELECT name FROM manufacturer ORDER BY lower(name)`)
	if err != nil {
		return nil, nil, nil, err
	}
	holdTypes, err = column[string](ctx, pool, `SELECT name FROM hold_type ORDER BY name`)
	return holds, manufacturers, holdTypes, err
}

// Querier is what the read helpers need. Both *pgxpool.Pool and a transaction satisfy it.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// column runs a query with one column. The slice is never nil.
func column[T any](ctx context.Context, q Querier, query string) ([]T, error) {
	rows, err := q.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[T])
}

// KnownManufacturers returns the known spellings of the manufacturers, keyed by their lowercase
// form, so that a vote gets the known spelling ("flathold" -> "Flathold").
func KnownManufacturers(ctx context.Context, q Querier) (map[string]string, error) {
	names, err := column[string](ctx, q, `SELECT name FROM manufacturer`)
	if err != nil {
		return nil, err
	}
	known := make(map[string]string, len(names))
	for _, name := range names {
		known[strings.ToLower(name)] = name
	}
	return known, nil
}

// HasHold reports whether the hold is part of the newest sync, the holds that Read returns.
func HasHold(ctx context.Context, q Querier, id int64) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM hold
		WHERE id = $1 AND synced_at = (SELECT max(synced_at) FROM hold))`, id).Scan(&exists)
	return exists, err
}

// parseTrain parses train.jsonl. Every line must be a JSON object with a positive, unique id.
func parseTrain(data []byte) ([]hold, error) {
	var holds []hold
	seen := map[int64]bool{}
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var fields struct {
			ID           int64   `json:"id"`
			Manufacturer *string `json:"manufacturer"`
		}
		if err := json.Unmarshal(line, &fields); err != nil {
			return nil, fmt.Errorf("invalid line in train.jsonl: %w", err)
		}
		if fields.ID <= 0 {
			return nil, fmt.Errorf("hold id %d is not positive", fields.ID)
		}
		if seen[fields.ID] {
			return nil, fmt.Errorf("duplicate hold id %d", fields.ID)
		}
		seen[fields.ID] = true
		holds = append(holds, hold{id: fields.ID, metadata: line, manufacturer: fields.Manufacturer})
	}
	if len(holds) == 0 {
		return nil, errors.New("train.jsonl has no holds")
	}
	return holds, nil
}

type globalIndex struct {
	AllowedReferences struct {
		Manufacturers []string `json:"manufacturers"`
		HoldTypes     []string `json:"hold_types"`
	} `json:"allowed_references"`
}

func parseGlobalIndex(data []byte) (globalIndex, error) {
	var gi globalIndex
	if err := json.Unmarshal(data, &gi); err != nil {
		return gi, fmt.Errorf("invalid meta/global_index.json: %w", err)
	}
	return gi, nil
}

// cleanValue turns a dataset value into one that can be stored: null, "" and "unknown" (in any
// case) become "". The result is trimmed.
func cleanValue(s *string) string {
	if s == nil {
		return ""
	}
	v := strings.TrimSpace(*s)
	if v == "" || strings.EqualFold(v, "unknown") {
		return ""
	}
	return v
}
