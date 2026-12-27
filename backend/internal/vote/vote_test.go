package vote

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/database"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
)

// newStore creates a store with holds 1-7, two known manufacturers and two hold types.
func newStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES
		(1, '{}'), (2, '{}'), (3, '{}'), (4, '{}'), (5, '{}'), (6, '{}'), (7, '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ('Flathold'), ('Aix')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold_type (name) VALUES ('jug'), ('crimp')`); err != nil {
		t.Fatal(err)
	}
	return NewStore(pool), pool
}

func str(s string) *string { return &s }

// newVisitor creates a visitor and returns its id.
func newVisitor(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	token, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, HashToken(token)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// newAccount creates an account and returns its id.
func newAccount(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO account (name) VALUES ('test') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCastValidation(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	long := strings.Repeat("a", 101)
	tests := []struct {
		name   string
		values Values
		want   error // nil means valid
		stored string
	}{
		{"no value", Values{}, ErrInvalid, ""},
		{"only unknown", Values{Manufacturer: str("unknown"), Model: str("")}, ErrInvalid, ""},
		{"too long", Values{Manufacturer: &long}, ErrInvalid, ""},
		{"control character", Values{Manufacturer: str("a\nb")}, ErrInvalid, ""},
		{"unknown type", Values{Type: str("volume")}, ErrInvalid, ""},
		{"trimmed", Values{Manufacturer: str("  Flathold  ")}, nil, "Flathold"},
		{"known spelling", Values{Manufacturer: str("flathold")}, nil, "Flathold"},
		{"other brand", Values{Manufacturer: str("SomeBrand")}, nil, "SomeBrand"},
		{"known type", Values{Type: str("jug")}, nil, ""},
		{"unknown is no opinion", Values{Manufacturer: str("Flathold"), Model: str("UnKnOwn")}, nil, "Flathold"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := store.Cast(ctx, 1, voter, nil, tt.values)
			if tt.want != nil {
				if !errors.Is(err, tt.want) {
					t.Errorf("got %v, want %v", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("cast failed: %v", err)
			}
			if tt.stored == "" {
				return
			}
			var manufacturer *string
			if err := pool.QueryRow(ctx, `SELECT manufacturer FROM vote WHERE hold_id = 1 AND visitor_id = $1`, visitorID).Scan(&manufacturer); err != nil {
				t.Fatal(err)
			}
			if manufacturer == nil || *manufacturer != tt.stored {
				t.Errorf("manufacturer = %v, want %q", manufacturer, tt.stored)
			}
		})
	}
}

func TestCastOneVotePerHold(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("Aix")}); err != nil {
		t.Fatal(err)
	}
	// Casting again changes the vote instead of adding a second one.
	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("Flathold"), Size: str("M")}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote WHERE hold_id = 1 AND visitor_id = $1`, visitorID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("got %d votes on hold 1, want 1", count)
	}
	var manufacturer, size *string
	if err := pool.QueryRow(ctx, `SELECT manufacturer, size FROM vote WHERE hold_id = 1 AND visitor_id = $1`, visitorID).Scan(&manufacturer, &size); err != nil {
		t.Fatal(err)
	}
	if manufacturer == nil || *manufacturer != "Flathold" || size == nil || *size != "M" {
		t.Errorf("vote = (%v, %v), want (Flathold, M)", manufacturer, size)
	}
}

func TestCastWithoutValuesRemovesTheVote(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	voter := Voter{ID: newVisitor(t, pool)}

	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("Aix")}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Cast(ctx, 1, voter, nil, Values{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Mine != nil || *got.VotesLeft != 5 || len(got.Results.Manufacturer) != 0 {
		t.Errorf("vote is still there: %+v", got)
	}
}

func TestCastLimitOfFive(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	for id := int64(1); id <= 5; id++ {
		if _, err := store.Cast(ctx, id, voter, nil, Values{Manufacturer: str("Aix")}); err != nil {
			t.Fatalf("hold %d: %v", id, err)
		}
	}
	if _, err := store.Cast(ctx, 6, voter, nil, Values{Manufacturer: str("Aix")}); !errors.Is(err, ErrLoginRequired) {
		t.Errorf("6th hold: got %v, want ErrLoginRequired", err)
	}
	// Changing one of the 5 stays possible.
	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("Flathold")}); err != nil {
		t.Errorf("changing a vote: %v", err)
	}
}

// An account has no limit on votes.
func TestCastAccountNoLimit(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)
	voter := Voter{ID: accountID, IsAccount: true}

	for id := int64(1); id <= 7; id++ {
		if _, err := store.Cast(ctx, id, voter, nil, Values{Manufacturer: str("Aix")}); err != nil {
			t.Fatalf("hold %d: %v", id, err)
		}
	}
}

// Many requests at the same time: exactly 5 of the 7 holds can be voted on. The visitor's row
// is locked in the transaction, so the limit holds.
func TestCastLimitAtTheSameTime(t *testing.T) {
	store, pool := newStore(t)
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	var wg sync.WaitGroup
	errs := make(chan error, 7)
	for id := int64(1); id <= 7; id++ {
		wg.Go(func() {
			_, err := store.Cast(context.Background(), id, voter, nil, Values{Manufacturer: str("Aix")})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	var ok, refused int
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrLoginRequired):
			refused++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 5 || refused != 2 {
		t.Errorf("got %d votes and %d refusals, want 5 and 2", ok, refused)
	}
}

// A visitor that was removed (by a login) gets ErrLoginRequired, not a 500.
func TestCastRemovedVisitor(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	// Remove the visitor, as a login would.
	if _, err := pool.Exec(ctx, `DELETE FROM visitor WHERE id = $1`, visitorID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("Aix")}); !errors.Is(err, ErrLoginRequired) {
		t.Errorf("cast with removed visitor: got %v, want ErrLoginRequired", err)
	}
}

func TestResults(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	visitorID := newVisitor(t, pool)
	voter := Voter{ID: visitorID}

	// Imported votes of the old website.
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, model, type, size, imported) VALUES
		(1, 'Flathold', 'Grip', 'jug', 'M', true),
		(1, 'Flathold', 'grip', 'jug', 'M', true),
		(1, 'Aix', 'Grip', 'crimp', 'L', true),
		(1, 'Aix', 'Grip', 'crimp', 'L', true),
		(1, 'Aix', 'Grip', 'crimp', 'L', true),
		(1, 'Other', NULL, NULL, NULL, true)`); err != nil {
		t.Fatal(err)
	}
	// A vote of the visitor with different spellings.
	if _, err := store.Cast(ctx, 1, voter, nil, Values{Manufacturer: str("flathold"), Model: str("GRIP")}); err != nil {
		t.Fatal(err)
	}

	resp, err := store.HoldState(ctx, 1, voter)
	if err != nil {
		t.Fatal(err)
	}
	want := Results{
		// Aix and Flathold have 3 votes each: ordered by name. "flathold" counts together with
		// "Flathold" and is shown with the most used spelling.
		Manufacturer: []Count{{Value: "Aix", Votes: 3}, {Value: "Flathold", Votes: 3}, {Value: "Other", Votes: 1}},
		Model:        []Count{{Value: "Grip", Votes: 6}},
		Type:         []Count{{Value: "crimp", Votes: 3}, {Value: "jug", Votes: 2}},
		Size:         []Count{{Value: "L", Votes: 3}, {Value: "M", Votes: 2}},
	}
	if !reflect.DeepEqual(resp.Results, want) {
		t.Errorf("results:\n got %+v\nwant %+v", resp.Results, want)
	}
	if resp.Mine == nil || resp.Mine.Manufacturer == nil || *resp.Mine.Manufacturer != "Flathold" {
		t.Errorf("mine = %+v, want manufacturer Flathold (known spelling)", resp.Mine)
	}
	if resp.VotesLeft == nil || *resp.VotesLeft != 4 {
		t.Errorf("votes left = %v, want 4", resp.VotesLeft)
	}
}

func TestHoldStateWithoutVoter(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, imported) VALUES (1, 'Aix', true)`); err != nil {
		t.Fatal(err)
	}
	resp, err := store.HoldState(ctx, 1, Voter{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Mine != nil {
		t.Errorf("mine = %+v, want nil without a voter", resp.Mine)
	}
	if resp.VotesLeft == nil || *resp.VotesLeft != 5 {
		t.Errorf("votes left = %v, want 5", resp.VotesLeft)
	}
	if len(resp.Results.Manufacturer) != 1 || resp.Results.Manufacturer[0].Value != "Aix" {
		t.Errorf("results = %+v", resp.Results.Manufacturer)
	}
	// Empty fields are empty lists, not null.
	if resp.Results.Model == nil || len(resp.Results.Model) != 0 {
		t.Errorf("model = %+v, want an empty list", resp.Results.Model)
	}
}

func TestHoldStateAccountNoLimit(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)
	voter := Voter{ID: accountID, IsAccount: true}

	resp, err := store.HoldState(ctx, 1, voter)
	if err != nil {
		t.Fatal(err)
	}
	if resp.VotesLeft != nil {
		t.Errorf("votes left = %v, want nil for an account", resp.VotesLeft)
	}
}

func TestHoldStateNotFound(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	if _, err := store.HoldState(ctx, 99, Voter{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown hold: got %v, want ErrNotFound", err)
	}
	// A hold of an older sync cannot be voted on either.
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata, synced_at) VALUES (8, '{}', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	visitorID := newVisitor(t, pool)
	if _, err := store.Cast(ctx, 8, Voter{ID: visitorID}, nil, Values{Manufacturer: str("Aix")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("hold of an older sync: got %v, want ErrNotFound", err)
	}
}
