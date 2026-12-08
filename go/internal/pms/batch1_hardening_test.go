package pms

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type pagedFeedFake struct {
	*fakeBook
	pagedRevs map[int][]BookingRevision
	total     int
	limit     int
	pagesRead []int
}

func (p *pagedFeedFake) ListBookingRevisionsFeedPage(_ context.Context, _ string, page, _ int) ([]BookingRevision, int, int, error) {
	p.pagesRead = append(p.pagesRead, page)
	return p.pagedRevs[page], p.total, p.limit, nil
}

func TestFeedPagerAdvancesPastFailingHeadPageWithLimit10(t *testing.T) {
	bf := newBookFake()
	bf.failUpsert["bad-1"] = true
	pf := &pagedFeedFake{
		fakeBook: bf,
		total:    12,
		limit:    10,
		pagedRevs: map[int][]BookingRevision{
			1: append([]BookingRevision{revFor("bad-1", "new", "CZ")}, mkPage("p1-", 9)...),
			2: mkPage("p2-", 2),
		},
	}
	ing := newIngest(bf)
	ing.Provider = pf
	acked, failed, err := ing.PollUnackedFeed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acked != 11 || failed != 1 {
		t.Fatalf("acked=%d failed=%d, want 11/1 (pages=%v)", acked, failed, pf.pagesRead)
	}
}

type flakyProvisionProvider struct {
	*fakeProvider
	failAtRoom bool
	failAtRate bool
}

func (f *flakyProvisionProvider) CreateRoomType(ctx context.Context, rt RoomType) (RoomType, error) {
	if f.failAtRoom {
		f.failAtRoom = false
		return RoomType{}, errors.New("transient room create error")
	}
	return f.fakeProvider.CreateRoomType(ctx, rt)
}

func (f *flakyProvisionProvider) CreateRatePlan(ctx context.Context, rp RatePlan) (RatePlan, error) {
	if f.failAtRate {
		f.failAtRate = false
		return RatePlan{}, errors.New("transient rate create error")
	}
	return f.fakeProvider.CreateRatePlan(ctx, rp)
}

func TestProvisionApartmentResumesWithoutDuplicatesAfterMidFlightFailure(t *testing.T) {
	st := newFakeStore()
	prov := &flakyProvisionProvider{fakeProvider: &fakeProvider{}, failAtRoom: true, failAtRate: true}

	// Attempt 1: creates group + property, fails at room_type.
	if _, err := ProvisionApartment(context.Background(), st, prov, 1, 10, "channex", "Flat A", "CZK", "Europe/Prague", 2, testNow); err == nil {
		t.Fatal("attempt 1 should fail at room_type")
	}
	// Attempt 2: reuses persisted property (no duplicate CreateProperty!), creates room_type, fails at rate_plan.
	if _, err := ProvisionApartment(context.Background(), st, prov, 1, 10, "channex", "Flat A", "CZK", "Europe/Prague", 2, testNow); err == nil {
		t.Fatal("attempt 2 should fail at rate_plan")
	}
	// Attempt 3: reuses property + room_type, completes rate_plan.
	rec, err := ProvisionApartment(context.Background(), st, prov, 1, 10, "channex", "Flat A", "CZK", "Europe/Prague", 2, testNow)
	if err != nil {
		t.Fatalf("attempt 3 failed: %v", err)
	}
	if rec.Status != "active" || rec.ExternalPropertyID == "" || rec.ExternalRoomTypeID == "" || rec.ExternalRatePlanID == "" {
		t.Fatalf("incomplete record: %+v", rec)
	}
	propCalls, roomCalls, rateCalls := 0, 0, 0
	for _, c := range prov.calls {
		switch c {
		case "CreateProperty":
			propCalls++
		case "CreateRoomType":
			roomCalls++
		case "CreateRatePlan":
			rateCalls++
		}
	}
	if propCalls != 1 || roomCalls != 1 || rateCalls != 1 {
		t.Fatalf("remote create counts property=%d room=%d rate=%d, want 1/1/1 (calls=%v)", propCalls, roomCalls, rateCalls, prov.calls)
	}
}

// TestPGStoreBookingLifecycleAndAvailability verifies P1 #1, #2, #3 against
// real migrated Postgres (runs in CI where UBYHOST_TEST_DATABASE_URL is set).
func TestPGStoreBookingLifecycleAndAvailability(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('pms-life@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Vinohrady 1', 1, 'tok-pms-1', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	store := &PGStore{Pool: pool}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-p1", ExternalRoomTypeID: "ext-rt1", ExternalRatePlanID: "ext-rp1",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}

	d1 := now.AddDate(0, 0, 10).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 12).Format(time.DateOnly)
	d3 := now.AddDate(0, 0, 14).Format(time.DateOnly)

	// 1. New booking -> reservation + atomic availability=0 outbox row.
	rev1 := BookingRevision{
		ID: "rev-1", BookingID: "bk-1", PropertyID: "ext-p1", Status: "new", OTAName: "BookingCom",
		ArrivalDate: d1, DepartureDate: d2, InsertedAt: "2026-12-08T10:00:00Z",
		Customer: GuestContact{Mail: "g@example.com", Phone: "+420 777 123 456", Country: "DE"},
		Rooms:    []RoomStay{{Occupancy: Occupancy{Adults: 2}}},
	}
	if err := store.UpsertFromRevision(ctx, BookingInput{
		OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: rev1, ForeignGuest: true,
	}); err != nil {
		t.Fatalf("new booking: %v", err)
	}
	var outboxCount int
	var payloadJSON string
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), MAX(payload_json) FROM pms_ari_outbox WHERE apartment_id = $1 AND kind = 'availability'`, aptID).Scan(&outboxCount, &payloadJSON); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 1 {
		t.Fatalf("expected 1 availability outbox row after new booking, got %d", outboxCount)
	}
	var updates []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) == 0 || updates[0].Availability != 0 {
		t.Fatalf("want availability=0 update, got %s", payloadJSON)
	}

	// 2. Date move d1..d2 -> d2..d3 + cancellation -> stale revision rev-old ignored!
	revCancel := rev1
	revCancel.ID = "rev-3-cancel"
	revCancel.Status = "cancelled"
	revCancel.ArrivalDate = d2
	revCancel.DepartureDate = d3
	revCancel.InsertedAt = "2026-12-08T12:00:00Z"
	if err := store.UpsertFromRevision(ctx, BookingInput{
		OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: revCancel,
	}); err != nil {
		t.Fatalf("cancel booking: %v", err)
	}
	revStale := rev1
	revStale.ID = "rev-2-stale"
	revStale.Status = "modified"
	revStale.InsertedAt = "2026-12-08T11:00:00Z"
	if err := store.UpsertFromRevision(ctx, BookingInput{
		OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: revStale,
	}); err != nil {
		t.Fatalf("stale rev: %v", err)
	}
	var finalStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM reservation WHERE apartment_id = $1 AND uid = 'channex:bk-1'`, aptID).Scan(&finalStatus); err != nil {
		t.Fatal(err)
	}
	if finalStatus != "cancelled" {
		t.Fatalf("stale revision resurrected cancelled booking: status=%s", finalStatus)
	}

	// 3. Unmapped property recorded durably in pms_unmapped_revision.
	unmappedRev := BookingRevision{ID: "rev-unmapped", BookingID: "bk-u", PropertyID: "unknown-prop", Status: "new"}
	if err := store.RecordUnmappedRevision(ctx, "channex", unmappedRev, now); err != nil {
		t.Fatal(err)
	}
	var uCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_unmapped_revision WHERE revision_id = 'rev-unmapped'`).Scan(&uCount); err != nil || uCount != 1 {
		t.Fatalf("unmapped revision not persisted: count=%d err=%v", uCount, err)
	}
}
