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
