package ai

import (
	"context"
	"errors"
	"testing"
	"time"
)

func listingMockPool(t *testing.T) (GuideListingImport, int64, int64) {
	t.Helper()
	pool := guideTestPool(t)
	owner := guideSeedUser(t, pool, "listing-owner", "host")
	apt := guideSeedApartment(t, pool, owner, "Loft Vinohrady")
	g := NewGuideListingImport(pool, guideTestEnv(nil), guideTestLookup(guideTestEnv(nil)), guideTestClock, true)
	return g, owner, apt
}

func TestGuideListingMockSeedsCzechDraftsWithoutOutboundCall(t *testing.T) {
	g, owner, apt := listingMockPool(t)
	ctx := context.Background()
	mode, err := g.Request(ctx, owner, apt, "https://www.airbnb.com/rooms/12345", guideTestClock())
	if err != nil || mode != ListingImportMock {
		t.Fatalf("mode %q err %v, want mock and no error", mode, err)
	}
	pool := g.s.pool
	if n := guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1 AND state = 'check' AND source = 'airbnb'`, apt); n < 8 {
		t.Fatalf("mock drafts = %d, want at least 8 organised cards", n)
	}
	for _, kind := range []string{"wifi", "keys"} {
		if n := guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1 AND kind = $2 AND state = 'check'`, apt, kind); n != 0 {
			t.Errorf("mock wrote host-only kind %s as a draft", kind)
		}
	}
	if n := guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_import WHERE apartment_id = $1`, apt); n != 0 {
		t.Errorf("mock must not queue a real import, found %d guide_import rows", n)
	}

	before := guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1`, apt)
	if _, err := g.Request(ctx, owner, apt, "https://www.airbnb.com/rooms/12345", guideTestClock()); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if after := guideTestCount(t, pool, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1`, apt); after != before {
		t.Errorf("second run changed the number of cards: %d -> %d", before, after)
	}
}

func TestGuideListingMockKeepsHostTextAndDoneCards(t *testing.T) {
	g, owner, apt := listingMockPool(t)
	pool := g.s.pool
	guideTestExec(t, pool, `INSERT INTO guide_item (apartment_id, topic, kind, title, steps, state, source, sort_order, created_at, updated_at)
		VALUES ($1, 'arrival', 'checkin', '', 'Přijedete v 17:00, klíč je u sousedky.', 'done', 'host', 1, '2026-01-01T00:00:00+00:00', '2026-01-01T00:00:00+00:00')`, apt)
	if _, err := g.Request(context.Background(), owner, apt, "https://www.booking.com/hotel/cz/loft-vinohrady.html", guideTestClock()); err != nil {
		t.Fatalf("request: %v", err)
	}
	var steps, state string
	if err := pool.QueryRow(context.Background(), `SELECT steps, state FROM guide_item WHERE apartment_id = $1 AND kind = 'checkin'`, apt).Scan(&steps, &state); err != nil {
		t.Fatal(err)
	}
	if state != "done" || steps != "Přijedete v 17:00, klíč je u sousedky." {
		t.Errorf("host card overwritten: state %q steps %q", state, steps)
	}
}

func TestGuideListingRefusesAnotherOwnersApartment(t *testing.T) {
	g, _, apt := listingMockPool(t)
	stranger := guideSeedUser(t, g.s.pool, "stranger", "host")
	_, err := g.Request(context.Background(), stranger, apt, "https://www.airbnb.com/rooms/12345", guideTestClock())
	if !errors.Is(err, ErrListingImportApt) {
		t.Fatalf("err = %v, want ErrListingImportApt", err)
	}
	if n := guideTestCount(t, g.s.pool, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1`, apt); n != 0 {
		t.Errorf("refused request wrote %d cards", n)
	}
}

func TestGuideListingRefusesArchivedApartment(t *testing.T) {
	g, owner, apt := listingMockPool(t)
	guideTestExec(t, g.s.pool, `UPDATE apartment SET archived_at = '2026-02-01T00:00:00+00:00' WHERE id = $1`, apt)
	_, err := g.Request(context.Background(), owner, apt, "https://www.airbnb.com/rooms/12345", time.Now())
	if !errors.Is(err, ErrListingImportApt) {
		t.Fatalf("err = %v, want ErrListingImportApt", err)
	}
}
