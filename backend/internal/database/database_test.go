package database

import (
	"context"
	"sync"
	"testing"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
)

func TestMigrateTwice(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()

	applied, err := Migrate(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if applied == 0 {
		t.Error("no migration applied to an empty database")
	}
	applied, err = Migrate(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if applied != 0 {
		t.Errorf("second run applied %d migrations, want 0", applied)
	}
}

func TestMigrateFromSeveralCopiesAtOnce(t *testing.T) {
	pool := dbtest.New(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, err := Migrate(context.Background(), pool); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

// Every migration must be reversible, or a failed release cannot be undone.
func TestMigrationsCanBeUndone(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	provider, err := newProvider(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()

	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var left int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name <> 'goose_db_version'`).Scan(&left)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d tables left after undoing all migrations", left)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Errorf("migrate again after undoing: %v", err)
	}
}

func TestManufacturerNamesIgnoreCase(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ('Flathold')`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"FlatHold", " Lapis", ""} {
		if _, err := pool.Exec(ctx, `INSERT INTO manufacturer (name) VALUES ($1)`, name); err == nil {
			t.Errorf("manufacturer %q was accepted", name)
		}
	}
}

// A vote is imported from the old website, cast by a visitor, or cast by an account, never more
// than one of the three. There is one vote per voter and hold.
func TestVoteOneOwner(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES (1, '{}')`); err != nil {
		t.Fatal(err)
	}
	var visitorID int64
	if err := pool.QueryRow(ctx, `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, []byte("hash")).Scan(&visitorID); err != nil {
		t.Fatal(err)
	}
	var accountID int64
	if err := pool.QueryRow(ctx, `INSERT INTO account (name) VALUES ('test') RETURNING id`).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name    string
		query   string
		args    []any
		wantErr bool
	}{
		{"imported", `INSERT INTO vote (hold_id, imported) VALUES (1, true)`, nil, false},
		{"visitor vote", `INSERT INTO vote (hold_id, imported, visitor_id) VALUES (1, false, $1)`, []any{visitorID}, false},
		{"account vote", `INSERT INTO vote (hold_id, imported, account_id) VALUES (1, false, $1)`, []any{accountID}, false},
		{"imported with visitor", `INSERT INTO vote (hold_id, imported, visitor_id) VALUES (1, true, $1)`, []any{visitorID}, true},
		{"imported with account", `INSERT INTO vote (hold_id, imported, account_id) VALUES (1, true, $1)`, []any{accountID}, true},
		{"visitor and account", `INSERT INTO vote (hold_id, visitor_id, account_id) VALUES (1, $1, $2)`, []any{visitorID, accountID}, true},
		{"neither", `INSERT INTO vote (hold_id, imported) VALUES (1, false)`, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tt.query, tt.args...)
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, visitor_id) VALUES (1, $1)`, visitorID); err == nil {
		t.Error("second vote of the same visitor on the same hold was accepted")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, account_id) VALUES (1, $1)`, accountID); err == nil {
		t.Error("second vote of the same account on the same hold was accepted")
	}
}
