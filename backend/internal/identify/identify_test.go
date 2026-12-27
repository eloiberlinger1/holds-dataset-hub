package identify

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/catalogue"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

// newStore creates a store with holds 1-3, known manufacturers and hold types.
func newStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES
		(1, '{"id":1,"manufacturer":"Flathold","model":"Grip","type":"jug","size":"M"}'),
		(2, '{"id":2,"manufacturer":"unknown","model":null,"type":"crimp","size":""}'),
		(3, '{"id":3,"manufacturer":"Aix"}')`); err != nil {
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

// newAccount creates an account and returns its id.
func newAccount(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO account (name) VALUES ('test') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHolds(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()

	// Votes on hold 1.
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, model, type, size, imported) VALUES
		(1, 'Flathold', 'Grip', 'jug', 'M', true),
		(1, 'flathold', 'grip', 'jug', 'M', true),
		(1, 'Aix', NULL, NULL, NULL, true)`); err != nil {
		t.Fatal(err)
	}

	holds, err := store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(holds) != 3 {
		t.Fatalf("got %d holds, want 3", len(holds))
	}

	// Hold 1: no identification, values from the dataset.
	h1 := holds[0]
	if h1.ID != 1 {
		t.Errorf("first hold id = %d, want 1", h1.ID)
	}
	if h1.IsConfirmed {
		t.Error("hold 1 should not be confirmed")
	}
	if !h1.HasNewAnswers {
		t.Error("hold 1 should have new answers (Aix)")
	}
	if holds[1].HasNewAnswers {
		t.Error("hold 2 has no votes, so it should not have new answers")
	}
	if h1.Values.Manufacturer == nil || *h1.Values.Manufacturer != "Flathold" {
		t.Errorf("hold 1 values.manufacturer = %v, want Flathold", h1.Values.Manufacturer)
	}
	if h1.Values.Model == nil || *h1.Values.Model != "Grip" {
		t.Errorf("hold 1 values.model = %v, want Grip", h1.Values.Model)
	}
	// Results: flathold and Flathold count together.
	if len(h1.Results.Manufacturer) != 2 {
		t.Errorf("hold 1 manufacturer results = %+v, want 2 entries", h1.Results.Manufacturer)
	}

	// Hold 2: "unknown", null and "" in the dataset become nil.
	h2 := holds[1]
	if h2.Values.Manufacturer != nil {
		t.Errorf("hold 2 values.manufacturer = %v, want nil (unknown)", h2.Values.Manufacturer)
	}
	if h2.Values.Model != nil {
		t.Errorf("hold 2 values.model = %v, want nil (null)", h2.Values.Model)
	}
	if h2.Values.Size != nil {
		t.Errorf("hold 2 values.size = %v, want nil (empty)", h2.Values.Size)
	}
}

func TestConfirm(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)

	// Confirm hold 1 with all four values.
	hold, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("ArtLine"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !hold.IsConfirmed {
		t.Error("hold should be confirmed")
	}
	if hold.HasNewAnswers {
		t.Error("hold should not have new answers right after confirming")
	}
	if hold.Values.Manufacturer == nil || *hold.Values.Manufacturer != "ArtLine" {
		t.Errorf("values.manufacturer = %v, want ArtLine", hold.Values.Manufacturer)
	}
	// A new brand is added to the known manufacturers.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM manufacturer WHERE name = 'ArtLine'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Error("ArtLine was not added to manufacturers")
	}
	// The identification row stores who and when.
	var confirmedBy int64
	var confirmedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT confirmed_by, confirmed_at FROM identification WHERE hold_id = 1`).Scan(&confirmedBy, &confirmedAt); err != nil {
		t.Fatal(err)
	}
	if confirmedBy != accountID {
		t.Errorf("confirmed_by = %d, want %d", confirmedBy, accountID)
	}

	// Change the identification: everything unknown.
	hold, err = store.Confirm(ctx, 1, accountID, vote.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if hold.Values.Manufacturer != nil || hold.Values.Model != nil || hold.Values.Type != nil || hold.Values.Size != nil {
		t.Errorf("values = %+v, want all nil", hold.Values)
	}
}

func TestConfirmUnknownHold(t *testing.T) {
	store, _ := newStore(t)
	accountID := newAccount(t, store.pool)
	_, err := store.Confirm(t.Context(), 99, accountID, vote.Values{Manufacturer: str("Aix")})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestConfirmInvalidType(t *testing.T) {
	store, _ := newStore(t)
	accountID := newAccount(t, store.pool)
	_, err := store.Confirm(t.Context(), 1, accountID, vote.Values{Type: str("volume")})
	if !errors.Is(err, vote.ErrInvalid) {
		t.Errorf("got %v, want ErrInvalid", err)
	}
}

func TestHasNewAnswers(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)

	// Confirm hold 1.
	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("Flathold"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	}); err != nil {
		t.Fatal(err)
	}

	// No new answers yet.
	holds, err := store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if holds[0].HasNewAnswers {
		t.Error("hold 1 should not have new answers")
	}

	// A new vote that differs from the confirmed value, after the confirmation.
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, imported, updated_at) VALUES
		(1, 'OtherBrand', true, now() + interval '1 second')`); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !holds[0].HasNewAnswers {
		t.Error("hold 1 should have new answers (different brand voted after confirmation)")
	}

	// A vote that only differs in case does not count.
	if _, err := pool.Exec(ctx, `DELETE FROM vote WHERE hold_id = 1 AND manufacturer = 'OtherBrand'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, imported, updated_at) VALUES
		(1, 'flathold', true, now() + interval '1 second')`); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if holds[0].HasNewAnswers {
		t.Error("hold 1 should not have new answers (same brand, different case)")
	}

	// A vote before the confirmation does not count.
	if _, err := pool.Exec(ctx, `DELETE FROM vote WHERE hold_id = 1 AND manufacturer = 'flathold'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, imported, updated_at) VALUES
		(1, 'OtherBrand', true, now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if holds[0].HasNewAnswers {
		t.Error("hold 1 should not have new answers (vote before confirmation)")
	}
}

func TestHiddenAnswers(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()

	// Votes on hold 1.
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, manufacturer, model, imported) VALUES
		(1, 'Flathold', 'Grip', true),
		(1, 'insult', 'Grip', true)`); err != nil {
		t.Fatal(err)
	}

	// Hide the insult.
	if err := store.SetHidden(ctx, "manufacturer", "INSULT", true); err != nil {
		t.Fatal(err)
	}

	holds, err := store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h1 := holds[0]
	// The maintainer results mark the hidden answer.
	var foundHidden bool
	for _, c := range h1.Results.Manufacturer {
		if c.Value == "insult" && c.Hidden {
			foundHidden = true
		}
	}
	if !foundHidden {
		t.Errorf("maintainer results should mark 'insult' as hidden: %+v", h1.Results.Manufacturer)
	}

	// Show it again.
	if err := store.SetHidden(ctx, "manufacturer", "insult", false); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range holds[0].Results.Manufacturer {
		if c.Hidden {
			t.Errorf("answer should not be hidden anymore: %+v", c)
		}
	}
}

func TestSetHiddenInvalid(t *testing.T) {
	store, _ := newStore(t)
	ctx := t.Context()

	if err := store.SetHidden(ctx, "color", "red", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown field: got %v, want ErrInvalid", err)
	}
	if err := store.SetHidden(ctx, "manufacturer", "  ", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty value: got %v, want ErrInvalid", err)
	}
}

func TestIsPublished(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)

	// Hold 1 metadata: Flathold / Grip / jug / M. Confirm the same values.
	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("Flathold"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	}); err != nil {
		t.Fatal(err)
	}
	holds, err := store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !holds[0].IsPublished {
		t.Error("hold 1 should be published (values equal the dataset)")
	}

	// The routine would publish another spelling.
	if _, err := pool.Exec(ctx, `UPDATE hold SET metadata = metadata || '{"manufacturer":"FlatHold"}' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if holds, err = store.Holds(ctx); err != nil {
		t.Fatal(err)
	}
	if holds[0].IsPublished {
		t.Error("hold 1 should not be published (another spelling)")
	}

	// Confirm different values.
	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("Aix"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	}); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if holds[0].IsPublished {
		t.Error("hold 1 should not be published (manufacturer differs)")
	}

	// Hold 2 metadata: unknown / null / crimp / "". Confirm unknown for all.
	if _, err := store.Confirm(ctx, 2, accountID, vote.Values{
		Type: str("crimp"),
	}); err != nil {
		t.Fatal(err)
	}
	holds, err = store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !holds[1].IsPublished {
		t.Error("hold 2 should be published (null and unknown are the same)")
	}
}

// A later sync does not undo the identification: Read applies it in SQL.
func TestIdentificationSurvivesSync(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)

	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("ArtLine"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate a sync that changes the hold metadata.
	if _, err := pool.Exec(ctx, `UPDATE hold SET metadata = '{"id":1,"manufacturer":"Flathold","model":"Other","type":"crimp","size":"L"}', synced_at = now() WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	// The identification is still there.
	holds, err := store.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !holds[0].IsConfirmed {
		t.Error("hold 1 should still be confirmed after a sync")
	}
	if holds[0].Values.Manufacturer == nil || *holds[0].Values.Manufacturer != "ArtLine" {
		t.Errorf("values.manufacturer = %v, want ArtLine", holds[0].Values.Manufacturer)
	}
}

func TestCatalogueReadAppliesIdentification(t *testing.T) {
	store, pool := newStore(t)
	ctx := t.Context()
	accountID := newAccount(t, pool)

	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{
		Manufacturer: str("ArtLine"),
		Model:        str("Grip"),
		Type:         str("jug"),
		Size:         str("M"),
	}); err != nil {
		t.Fatal(err)
	}

	// catalogue.Read applies the identification in SQL.
	holds, _, _, err := catalogue.Read(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(holds) != 3 {
		t.Fatalf("got %d holds, want 3", len(holds))
	}
	var h1 map[string]any
	if err := json.Unmarshal(holds[0], &h1); err != nil {
		t.Fatal(err)
	}
	if h1["manufacturer"] != "ArtLine" {
		t.Errorf("manufacturer = %v, want ArtLine", h1["manufacturer"])
	}

	// A hold without identification keeps its metadata.
	var h3 map[string]any
	if err := json.Unmarshal(holds[2], &h3); err != nil {
		t.Fatal(err)
	}
	if h3["manufacturer"] != "Aix" {
		t.Errorf("hold 3 manufacturer = %v, want Aix (no identification)", h3["manufacturer"])
	}

	// A null identification value becomes "unknown".
	if _, err := store.Confirm(ctx, 1, accountID, vote.Values{Type: str("jug")}); err != nil {
		t.Fatal(err)
	}
	holds, _, _, err = catalogue.Read(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(holds[0], &h1); err != nil {
		t.Fatal(err)
	}
	if h1["manufacturer"] != "unknown" {
		t.Errorf("manufacturer = %v, want unknown (null identification)", h1["manufacturer"])
	}
}
