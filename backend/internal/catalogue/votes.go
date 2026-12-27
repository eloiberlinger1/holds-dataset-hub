package catalogue

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// vote is one vote of the old website, ready to be inserted. A nil field is not stored.
type vote struct {
	holdID       int64
	manufacturer *string
	model        *string
	holdType     *string
	size         *string
	fileRating   *int16
	createdAt    time.Time
}

// ImportVotes replaces the votes imported from the old website with the ones in the dataset.
// It reads <10-digit id>/votes.json of every hold from the main and staging revisions, at most
// 6 requests at a time; a 404 means no votes. Then, in one transaction, it deletes all votes
// with imported = true and inserts the new ones, so it can be run again. Votes of new visitors
// (imported = false) are never touched. It returns how many votes it imported. If any file
// cannot be read or parsed, nothing changes.
func ImportVotes(ctx context.Context, pool *pgxpool.Pool, client *Client) (int, error) {
	holdIDs, err := column[int64](ctx, pool, `SELECT id FROM hold ORDER BY id`)
	if err != nil {
		return 0, err
	}

	// Known manufacturers, to give a vote the known spelling ("flathold" -> "Flathold").
	names, err := column[string](ctx, pool, `SELECT name FROM manufacturer`)
	if err != nil {
		return 0, err
	}
	known := map[string]string{}
	for _, name := range names {
		known[strings.ToLower(name)] = name
	}

	// Fetch the votes of every hold from both revisions, at most 6 requests at a time.
	sem := make(chan struct{}, 6)
	type result struct {
		holdID int64
		votes  []vote
		err    error
	}
	results := make(chan result, 2*len(holdIDs))
	var wg sync.WaitGroup
	for _, holdID := range holdIDs {
		for _, revision := range []string{"main", "staging"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				path := fmt.Sprintf("%010d/votes.json", holdID)
				data, err := client.get(ctx, revision, path)
				if errors.Is(err, ErrNotFound) {
					results <- result{holdID: holdID}
					return
				}
				if err != nil {
					results <- result{holdID: holdID, err: err}
					return
				}
				votes, err := parseVotes(data, holdID)
				results <- result{holdID: holdID, votes: votes, err: err}
			}()
		}
	}
	wg.Wait()
	close(results)

	var all []vote
	for r := range results {
		if r.err != nil {
			return 0, fmt.Errorf("hold %d: %w", r.holdID, r.err)
		}
		all = append(all, r.votes...)
	}

	// The same vote on both revisions is imported once. A vote without any value and without
	// a rating is skipped.
	type voteKey struct {
		holdID       int64
		unixNano     int64
		manufacturer string
		model        string
		holdType     string
		size         string
		rating       int16
		hasRating    bool
	}
	seen := map[voteKey]bool{}
	var unique []vote
	for _, v := range all {
		if v.manufacturer == nil && v.model == nil && v.holdType == nil && v.size == nil && v.fileRating == nil {
			continue
		}
		if v.manufacturer != nil {
			if name, ok := known[strings.ToLower(*v.manufacturer)]; ok {
				v.manufacturer = &name
			}
		}
		key := voteKey{
			holdID:       v.holdID,
			unixNano:     v.createdAt.UTC().UnixNano(),
			manufacturer: deref(v.manufacturer),
			model:        deref(v.model),
			holdType:     deref(v.holdType),
			size:         deref(v.size),
			hasRating:    v.fileRating != nil,
		}
		if v.fileRating != nil {
			key.rating = *v.fileRating
		}
		if !seen[key] {
			seen[key] = true
			unique = append(unique, v)
		}
	}

	// Downloads end in any order.
	slices.SortFunc(unique, func(a, b vote) int {
		return cmp.Or(a.createdAt.Compare(b.createdAt), cmp.Compare(a.holdID, b.holdID))
	})

	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM vote WHERE imported = true`); err != nil {
		return 0, err
	}
	for _, v := range unique {
		if _, err := tx.Exec(ctx, `INSERT INTO vote
			(hold_id, manufacturer, model, type, size, file_rating, imported, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, true, $7, $7)`,
			v.holdID, v.manufacturer, v.model, v.holdType, v.size, v.fileRating, v.createdAt); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(unique), nil
}

// parseVotes parses one votes.json file. Two formats exist: a list (the old website) and an
// object keyed by user name. Only the fields that are stored are decoded: voter_fingerprint
// and the user names are never read.
func parseVotes(data []byte, holdID int64) ([]vote, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty votes.json")
	}
	switch trimmed[0] {
	case '[':
		return parseVoteList(trimmed, holdID)
	case '{':
		return parseVoteObject(trimmed, holdID)
	default:
		return nil, errors.New("votes.json is neither a list nor an object")
	}
}

func parseVoteList(data []byte, holdID int64) ([]vote, error) {
	var list []struct {
		Manufacturer *string `json:"hold_manufacturer"`
		Model        *string `json:"hold_model"`
		FileRating   *int16  `json:"hold_3d_file_rating"`
		Datetime     string  `json:"vote_datetime"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("invalid votes.json list: %w", err)
	}
	var votes []vote
	for _, v := range list {
		createdAt, err := time.Parse(time.RFC3339Nano, v.Datetime)
		if err != nil {
			return nil, fmt.Errorf("invalid vote_datetime %q: %w", v.Datetime, err)
		}
		votes = append(votes, vote{
			holdID:       holdID,
			manufacturer: cleanPtr(v.Manufacturer),
			model:        cleanPtr(v.Model),
			fileRating:   v.FileRating,
			createdAt:    createdAt,
		})
	}
	return votes, nil
}

func parseVoteObject(data []byte, holdID int64) ([]vote, error) {
	// The keys are Hugging Face user names; they are never stored or logged.
	var object map[string]struct {
		Manufacturer *string `json:"manufacturer"`
		Model        *string `json:"model"`
		Type         *string `json:"type"`
		Size         *string `json:"size"`
		Timestamp    int64   `json:"timestamp"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("invalid votes.json object: %w", err)
	}
	var votes []vote
	for _, v := range object {
		votes = append(votes, vote{
			holdID:       holdID,
			manufacturer: cleanPtr(v.Manufacturer),
			model:        cleanPtr(v.Model),
			holdType:     cleanPtr(v.Type),
			size:         cleanPtr(v.Size),
			createdAt:    time.UnixMilli(v.Timestamp).UTC(),
		})
	}
	return votes, nil
}

// cleanPtr turns "unknown", "" and null into nil, and trims the result.
func cleanPtr(s *string) *string {
	v := cleanValue(s)
	if v == "" {
		return nil
	}
	return &v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
