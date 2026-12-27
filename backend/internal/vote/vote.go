// Package vote stores the votes of visitors on holds and counts the results. A visitor is a
// browser without an account, recognized by a cookie whose token is only stored as its hash.
package vote

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/catalogue"
)

// Errors returned by Cast and HoldState.
var (
	ErrNotFound      = errors.New("hold not found")
	ErrInvalid       = errors.New("invalid vote")
	ErrLoginRequired = errors.New("login required: the visitor used all 5 votes")
	ErrTooMany       = errors.New("too many visitors from one address")
)

// maxVotesPerVisitor is how many holds a visitor without an account can vote on.
const maxVotesPerVisitor = 5

// maxValueChars is the longest accepted value of a vote field.
const maxValueChars = 100

// Values are the four fields of a vote. A nil field means no opinion.
type Values struct {
	Manufacturer *string `json:"manufacturer"`
	Model        *string `json:"model"`
	Type         *string `json:"type"`
	Size         *string `json:"size"`
}

// Count is one value with how many votes it got.
type Count struct {
	Value string `json:"value"`
	Votes int    `json:"votes"`
}

// Results holds the vote counts of the four fields of a hold. Spellings that differ only in
// case count together and are shown with the most used spelling.
type Results struct {
	Manufacturer []Count `json:"manufacturer"`
	Model        []Count `json:"model"`
	Type         []Count `json:"type"`
	Size         []Count `json:"size"`
}

// Response is the answer of the voting endpoints. Mine is nil when the visitor has not voted on the hold.
type Response struct {
	Results   Results `json:"results"`
	Mine      *Values `json:"mine"`
	VotesLeft int     `json:"votes_left"`
}

// Store reads and writes votes in the database.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore returns a store on the given pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// VisitorByHash returns the id of the visitor with this token hash, or false when there is none.
func (s *Store) VisitorByHash(ctx context.Context, hash []byte) (int64, bool, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM visitor WHERE token_hash = $1`, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// Cast saves or changes the visitor's vote on a hold and returns the state of the hold after
// the vote. One vote per hold: casting again changes it. When visitorID is 0, a new visitor
// with tokenHash is created; the caller sets the cookie only after Cast succeeds.
//
// The visitor's row is locked in the transaction, so that votes arriving at the same time are
// serialized here and the limit of 5 holds cannot be exceeded. A hold that is not part of the
// newest sync cannot be voted on.
func (s *Store) Cast(ctx context.Context, holdID int64, visitorID int64, tokenHash []byte, values Values) (Response, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if visitorID == 0 {
		if err := tx.QueryRow(ctx, `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, tokenHash).Scan(&visitorID); err != nil {
			return Response{}, err
		}
	}
	var locked int64
	if err := tx.QueryRow(ctx, `SELECT id FROM visitor WHERE id = $1 FOR UPDATE`, visitorID).Scan(&locked); err != nil {
		return Response{}, err
	}

	exists, err := catalogue.HasHold(ctx, tx, holdID)
	if err != nil {
		return Response{}, err
	}
	if !exists {
		return Response{}, ErrNotFound
	}

	cleaned, err := cleanValues(ctx, tx, values)
	if err != nil {
		return Response{}, err
	}

	held, err := votedHoldIDs(ctx, tx, visitorID)
	if err != nil {
		return Response{}, err
	}
	if !held[holdID] && len(held) >= maxVotesPerVisitor {
		return Response{}, ErrLoginRequired
	}

	if _, err := tx.Exec(ctx, `INSERT INTO vote (hold_id, visitor_id, manufacturer, model, type, size, imported)
		VALUES ($1, $2, $3, $4, $5, $6, false)
		ON CONFLICT (hold_id, visitor_id) DO UPDATE SET
			manufacturer = EXCLUDED.manufacturer, model = EXCLUDED.model,
			type = EXCLUDED.type, size = EXCLUDED.size, updated_at = now()`,
		holdID, visitorID, cleaned.Manufacturer, cleaned.Model, cleaned.Type, cleaned.Size); err != nil {
		return Response{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Response{}, err
	}
	return s.HoldState(ctx, holdID, visitorID)
}

// HoldState returns the results of a hold, the own vote of the visitor and how many votes are
// left. A visitorID of 0 means no visitor: no own vote and all votes left.
func (s *Store) HoldState(ctx context.Context, holdID int64, visitorID int64) (Response, error) {
	exists, err := catalogue.HasHold(ctx, s.pool, holdID)
	if err != nil {
		return Response{}, err
	}
	if !exists {
		return Response{}, ErrNotFound
	}
	results, err := s.results(ctx, holdID)
	if err != nil {
		return Response{}, err
	}
	resp := Response{Results: results, VotesLeft: maxVotesPerVisitor}
	if visitorID == 0 {
		return resp, nil
	}
	mine, used, err := s.mine(ctx, holdID, visitorID)
	if err != nil {
		return Response{}, err
	}
	resp.Mine = mine
	resp.VotesLeft = max(0, maxVotesPerVisitor-used)
	return resp, nil
}

// results counts the votes of a hold for each of the four fields. Imported votes count too.
func (s *Store) results(ctx context.Context, holdID int64) (Results, error) {
	rows, err := s.pool.Query(ctx, `SELECT manufacturer, model, type, size FROM vote WHERE hold_id = $1`, holdID)
	if err != nil {
		return Results{}, err
	}
	defer rows.Close()
	var counters [4]counter
	for rows.Next() {
		var values [4]*string
		if err := rows.Scan(&values[0], &values[1], &values[2], &values[3]); err != nil {
			return Results{}, err
		}
		for i, v := range values {
			counters[i].add(v)
		}
	}
	if err := rows.Err(); err != nil {
		return Results{}, err
	}
	return Results{
		Manufacturer: counters[0].counts(),
		Model:        counters[1].counts(),
		Type:         counters[2].counts(),
		Size:         counters[3].counts(),
	}, nil
}

// mine returns the own vote of the visitor on the hold and how many holds the visitor voted on.
func (s *Store) mine(ctx context.Context, holdID int64, visitorID int64) (*Values, int, error) {
	mine := &Values{}
	err := s.pool.QueryRow(ctx, `SELECT manufacturer, model, type, size FROM vote
		WHERE hold_id = $1 AND visitor_id = $2`, holdID, visitorID).
		Scan(&mine.Manufacturer, &mine.Model, &mine.Type, &mine.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		mine = nil
	} else if err != nil {
		return nil, 0, err
	}
	var used int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vote WHERE visitor_id = $1`, visitorID).Scan(&used); err != nil {
		return nil, 0, err
	}
	return mine, used, nil
}

// votedHoldIDs returns the holds a visitor voted on.
func votedHoldIDs(ctx context.Context, q catalogue.Querier, visitorID int64) (map[int64]bool, error) {
	rows, err := q.Query(ctx, `SELECT hold_id FROM vote WHERE visitor_id = $1`, visitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	held := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		held[id] = true
	}
	return held, rows.Err()
}

// cleanValues trims the values and checks them: at most 100 characters, no control characters,
// a hold type that exists, and the known spelling of a manufacturer. At least one value is needed.
func cleanValues(ctx context.Context, q catalogue.Querier, values Values) (Values, error) {
	known, err := catalogue.KnownManufacturers(ctx, q)
	if err != nil {
		return Values{}, err
	}
	var out Values
	if out.Manufacturer, err = clean(values.Manufacturer); err != nil {
		return Values{}, err
	}
	if out.Model, err = clean(values.Model); err != nil {
		return Values{}, err
	}
	if out.Type, err = clean(values.Type); err != nil {
		return Values{}, err
	}
	if out.Size, err = clean(values.Size); err != nil {
		return Values{}, err
	}
	if out.Manufacturer != nil {
		if name, ok := known[strings.ToLower(*out.Manufacturer)]; ok {
			out.Manufacturer = &name
		}
	}
	if out.Type != nil {
		var exists bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM hold_type WHERE name = $1)`, *out.Type).Scan(&exists); err != nil {
			return Values{}, err
		}
		if !exists {
			return Values{}, ErrInvalid
		}
	}
	if out.Manufacturer == nil && out.Model == nil && out.Type == nil && out.Size == nil {
		return Values{}, ErrInvalid
	}
	return out, nil
}

// clean trims a value. "" and "unknown" (ignoring case) mean no opinion.
func clean(s *string) (*string, error) {
	if s == nil {
		return nil, nil
	}
	v := strings.TrimSpace(*s)
	if v == "" || strings.EqualFold(v, "unknown") {
		return nil, nil
	}
	if utf8.RuneCountInString(v) > maxValueChars || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return nil, ErrInvalid
	}
	return &v, nil
}

// counter aggregates the values of one field, grouping spellings that differ only in case.
type counter struct {
	groups map[string]*group
}

type group struct {
	votes     int
	spellings map[string]int
}

func (c *counter) add(v *string) {
	if v == nil {
		return
	}
	if c.groups == nil {
		c.groups = map[string]*group{}
	}
	key := strings.ToLower(*v)
	g := c.groups[key]
	if g == nil {
		g = &group{spellings: map[string]int{}}
		c.groups[key] = g
	}
	g.votes++
	g.spellings[*v]++
}

// counts returns the values most votes first, then by name, each shown with its most used
// spelling. The result is never nil.
func (c *counter) counts() []Count {
	out := make([]Count, 0, len(c.groups))
	for _, g := range c.groups {
		best, bestN := "", -1
		for spelling, n := range g.spellings {
			if n > bestN || (n == bestN && spelling < best) {
				best, bestN = spelling, n
			}
		}
		out = append(out, Count{Value: best, Votes: g.votes})
	}
	slices.SortFunc(out, func(a, b Count) int {
		return cmp.Or(cmp.Compare(b.Votes, a.Votes), strings.Compare(a.Value, b.Value))
	})
	return out
}
