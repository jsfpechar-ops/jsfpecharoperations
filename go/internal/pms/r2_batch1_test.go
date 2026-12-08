package pms

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// shrinkingFeedFake models Channex's real mutating feed: every ACK removes the
// item from pending immediately, shifting all subsequent items down.
type shrinkingFeedFake struct {
	*fakeBook
	pending []BookingRevision
	limit   int
}

func (s *shrinkingFeedFake) ListBookingRevisionsFeedPage(_ context.Context, _ string, page, _ int) ([]BookingRevision, int, int, error) {
	total := len(s.pending)
	start := (page - 1) * s.limit
	if start >= total {
		return nil, total, s.limit, nil
	}
	end := start + s.limit
	if end > total {
		end = total
	}
	out := make([]BookingRevision, end-start)
	copy(out, s.pending[start:end])
	return out, total, s.limit, nil
}

func (s *shrinkingFeedFake) AckBookingRevision(ctx context.Context, id string) error {
	if err := s.fakeBook.AckBookingRevision(ctx, id); err != nil {
		return err
	}
	next := s.pending[:0]
	for _, r := range s.pending {
		if r.ID != id {
			next = append(next, r)
		}
	}
	s.pending = next
	return nil
}

func TestShrinkingFeedDoesNotSkipRevisionsWhenPage1HasFailureAndLimit10(t *testing.T) {
	bf := newBookFake()
	bf.failUpsert["bad-0"] = true
	items := append([]BookingRevision{revFor("bad-0", "new", "CZ")}, mkPage("ok-", 11)...)
	sf := &shrinkingFeedFake{fakeBook: bf, pending: items, limit: 10}

	ing := newIngest(bf)
	ing.Provider = sf
	acked, failed, err := ing.PollUnackedFeed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acked != 11 || failed != 1 {
		t.Fatalf("acked=%d failed=%d remaining=%d, want 11/1/1", acked, failed, len(sf.pending))
	}
	if len(sf.pending) != 1 || sf.pending[0].ID != "bad-0" {
		t.Fatalf("expected only bad-0 remaining in shrinking feed, got %+v", sf.pending)
	}
}

func TestParseProviderTimeNormalizesOffsetsAndChannexMicros(t *testing.T) {
	t1, ok1 := parseProviderTime("2026-12-08T10:00:00+02:00")  // 08:00 UTC
	t2, ok2 := parseProviderTime("2026-12-08T09:00:00.123456") // 09:00 UTC
	if !ok1 || !ok2 || !t1.Before(t2) {
		t.Fatalf("want t1 (%v) < t2 (%v)", t1, t2)
	}
	if _, ok := parseProviderTime(""); ok {
		t.Fatal("empty string must not parse")
	}
}

// TestPGStoreTransactionalCancelAndMixedAvailability verifies against real
// migrated Postgres that:
//  1. Cancellation expires reservation_claim & writes domain_outbox inside the booking tx.
//  2. EnqueueEffectiveAvailabilityTx keeps occupied nights at 0 while opening vacant nights.
func TestPGStoreTransactionalCancelAndMixedAvailability(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('r2-cancel@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'R2 Flat', 1, 'tok-r2', '123456', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	store := &PGStore{Pool: pool}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-r2", ExternalRoomTypeID: "rt-r2", ExternalRatePlanID: "rp-r2",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}

	d1 := now.AddDate(0, 0, 5).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 7).Format(time.DateOnly)
	d3 := now.AddDate(0, 0, 9).Format(time.DateOnly)

	// Create active booking covering d1..d2.
	revNew := BookingRevision{
		ID: "r2-new", BookingID: "bk-r2", PropertyID: "ext-r2", Status: "new", OTAName: "BookingCom",
		ArrivalDate: d1, DepartureDate: d2, InsertedAt: "2026-12-08T08:00:00Z",
		Customer: GuestContact{Mail: "a@example.com", Country: "CZ"},
		Rooms:    []RoomStay{{Occupancy: Occupancy{Adults: 1}}},
	}
	if err := store.UpsertFromRevision(ctx, BookingInput{OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: revNew}); err != nil {
		t.Fatal(err)
	}

	// Verify opening full range d1..d3 via EnqueueEffectiveAvailabilityTx keeps d1..d2 at 0 and d2..d3 at 1!
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	daySet := map[string]struct{}{}
	CollectNightRange(daySet, d1, d3, now.Format(time.DateOnly))
	if err := LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptID, "channex", daySet, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var latestPayload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE apartment_id = $1 ORDER BY id DESC LIMIT 1`, aptID).Scan(&latestPayload); err != nil {
		t.Fatal(err)
	}
	var ups []AvailabilityUpdate
	if err := json.Unmarshal([]byte(latestPayload), &ups); err != nil || len(ups) != 2 || ups[0].Availability != 0 || ups[1].Availability != 1 {
		t.Fatalf("occupied night put back on sale! got %s", latestPayload)
	}

	// Attach a live reservation_claim row, then cancel the stay and verify transactional expiry + domain_outbox!
	var resID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM reservation WHERE apartment_id = $1 AND uid = 'channex:bk-r2'`, aptID).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation_claim (reservation_id, state, token_hash, created_at, updated_at)
		 VALUES ($1, 'claimed', 'secret-hash', $2, $2)`, resID, ts); err != nil {
		t.Fatal(err)
	}
	revCancel := revNew
	revCancel.ID = "r2-cancel"
	revCancel.Status = "cancelled"
	revCancel.InsertedAt = "2026-12-08T10:00:00+01:00" // 09:00 UTC > 08:00 UTC
	if err := store.UpsertFromRevision(ctx, BookingInput{OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: revCancel}); err != nil {
		t.Fatal(err)
	}
	var tokHash, lockedAt *string
	if err := pool.QueryRow(ctx, `SELECT token_hash, guest_access_locked_at FROM reservation_claim WHERE reservation_id = $1`, resID).Scan(&tokHash, &lockedAt); err != nil {
		t.Fatal(err)
	}
	if tokHash != nil || lockedAt == nil || *lockedAt == "" {
		t.Fatalf("claim not expired transactionally on cancel: token_hash=%v locked_at=%v", tokHash, lockedAt)
	}
	var outboxEvents int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM domain_outbox WHERE aggregate_id = $1 AND event_type = 'stay.cancelled'`, resID).Scan(&outboxEvents); err != nil || outboxEvents != 1 {
		t.Fatalf("domain_outbox stay.cancelled count=%d err=%v", outboxEvents, err)
	}
}
