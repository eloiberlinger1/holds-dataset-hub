// Package identify is for maintainers: it shows them the votes, saves what they decide about a hold, and hides
// answers that nobody should see.
package identify

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/catalogue"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

// Errors of Confirm and SetHidden. Confirm also returns vote.ErrInvalid.
var (
	ErrNotFound = errors.New("hold not found")
	ErrInvalid  = errors.New("invalid field or value")
)

// Hold is a hold with everything a maintainer needs to decide what it is.
type Hold struct {
	ID int64 `json:"id"`
	// Values are the confirmed ones, or else those of the dataset.
	Values  vote.Values  `json:"values"`
	Results vote.Results `json:"results"`
	// HasNewAnswers is true when someone gave another answer than Values since the hold was confirmed.
	HasNewAnswers bool `json:"has_new_answers"`
	IsConfirmed   bool `json:"is_confirmed"`
	// IsPublished is true when the dataset has the same values.
	IsPublished bool `json:"is_published"`
}

// Store reads and writes identifications and hidden answers in the database.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore returns a store on the given pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Holds returns all holds of the newest sync, ordered by id.
func (s *Store) Holds(ctx context.Context) ([]Hold, error) {
	return s.holds(ctx, 0)
}

// holds returns one hold, or all of them when id is 0.
func (s *Store) holds(ctx context.Context, id int64) ([]Hold, error) {
	hidden, err := vote.HiddenAnswers(ctx, s.pool)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `SELECT hold_id, updated_at, manufacturer, model, type, size
		FROM vote WHERE $1 = 0 OR hold_id = $1`, id)
	if err != nil {
		return nil, err
	}
	votes := map[int64][]vote.Values{}
	times := map[int64][]time.Time{}
	var holdID int64
	var updatedAt time.Time
	var v vote.Values
	if _, err := pgx.ForEachRow(rows, []any{&holdID, &updatedAt, &v.Manufacturer, &v.Model, &v.Type, &v.Size}, func() error {
		votes[holdID] = append(votes[holdID], v)
		times[holdID] = append(times[holdID], updatedAt)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT h.id, i.confirmed_at, i.manufacturer, i.model, i.type, i.size,
			h.metadata->>'manufacturer', h.metadata->>'model', h.metadata->>'type', h.metadata->>'size'
		FROM hold h LEFT JOIN identification i ON i.hold_id = h.id
		WHERE h.synced_at = (SELECT max(synced_at) FROM hold) AND ($1 = 0 OR h.id = $1) ORDER BY h.id`, id)
	if err != nil {
		return nil, err
	}
	holds := []Hold{}
	var confirmedAt *time.Time
	var confirmed, dataset vote.Values
	_, err = pgx.ForEachRow(rows, []any{
		&holdID, &confirmedAt, &confirmed.Manufacturer, &confirmed.Model, &confirmed.Type, &confirmed.Size,
		&dataset.Manufacturer, &dataset.Model, &dataset.Type, &dataset.Size,
	}, func() error {
		published := vote.Values{
			Manufacturer: catalogue.Known(dataset.Manufacturer), Model: catalogue.Known(dataset.Model),
			Type: catalogue.Known(dataset.Type), Size: catalogue.Known(dataset.Size),
		}
		hold := Hold{
			ID:          holdID,
			Values:      published,
			Results:     vote.CountVotes(votes[holdID], hidden),
			IsConfirmed: confirmedAt != nil,
			IsPublished: true,
		}
		if hold.IsConfirmed {
			hold.Values = confirmed
			hold.IsPublished = texts(confirmed) == texts(published)
		}
		for i, v := range votes[holdID] {
			if confirmedAt == nil || times[holdID][i].After(*confirmedAt) {
				hold.HasNewAnswers = hold.HasNewAnswers || hasOtherAnswer(v, hold.Values, hidden)
			}
		}
		holds = append(holds, hold)
		return nil
	})
	return holds, err
}

func hasOtherAnswer(answers, values vote.Values, hidden vote.Hidden) bool {
	current := texts(values)
	for i, answer := range texts(answers) {
		if answer != "" && !strings.EqualFold(answer, current[i]) && !hidden.Has(vote.Fields[i], answer) {
			return true
		}
	}
	return false
}

// texts makes values comparable: unknown is "".
func texts(values vote.Values) (out [4]string) {
	for i, value := range values.List() {
		if value != nil {
			out[i] = *value
		}
	}
	return out
}

// Confirm saves what a hold is: all four values at once, nil means unknown. The brand becomes a known one.
func (s *Store) Confirm(ctx context.Context, holdID, accountID int64, values vote.Values) (Hold, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Hold{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	exists, err := catalogue.HasHold(ctx, tx, holdID)
	if err != nil {
		return Hold{}, err
	}
	if !exists {
		return Hold{}, ErrNotFound
	}
	values, err = vote.CleanValues(ctx, tx, values)
	if err != nil {
		return Hold{}, err
	}
	if values.Manufacturer != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ($1) ON CONFLICT DO NOTHING`, values.Manufacturer); err != nil {
			return Hold{}, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO identification (hold_id, manufacturer, model, type, size, confirmed_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (hold_id) DO UPDATE SET
			manufacturer = EXCLUDED.manufacturer, model = EXCLUDED.model, type = EXCLUDED.type, size = EXCLUDED.size,
			confirmed_by = EXCLUDED.confirmed_by, confirmed_at = now()`,
		holdID, values.Manufacturer, values.Model, values.Type, values.Size, accountID); err != nil {
		return Hold{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Hold{}, err
	}

	holds, err := s.holds(ctx, holdID)
	if err != nil {
		return Hold{}, err
	}
	if len(holds) == 0 {
		return Hold{}, ErrNotFound
	}
	return holds[0], nil
}

// SetHidden hides an answer on all holds, or shows it again. The votes stay.
func (s *Store) SetHidden(ctx context.Context, field, value string, hidden bool) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || !slices.Contains(vote.Fields[:], field) {
		return ErrInvalid
	}
	query := `DELETE FROM hidden_answer WHERE field = $1 AND value = $2`
	if hidden {
		query = `INSERT INTO hidden_answer (field, value) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	}
	_, err := s.pool.Exec(ctx, query, field, value)
	return err
}
