package pms

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

type recordingBookingProvider struct {
	acked []string
}

func (p *recordingBookingProvider) ListBookingRevisionsFeed(_ context.Context, _ string) ([]BookingRevision, error) {
	return nil, nil
}
func (p *recordingBookingProvider) ListBookingsSince(_ context.Context, _ string) ([]BookingRevision, error) {
	return nil, nil
}
func (p *recordingBookingProvider) AckBookingRevision(_ context.Context, id string) error {
	p.acked = append(p.acked, id)
	return nil
}

// TestC2OTAAmendmentAndCancelRespectLiveFilingClaimPG covers matrix B01, B02, B03:
//   - B01: Active submission_claim blocks OTA amendment and cancellation, withholding
//     provider ACK so the revision remains recoverable.
//   - B03: Once the claim completes (sent -> filedConflict + exception, or failed/released
//     -> amendment/cancel applies cleanly), replaying the revision converges.
func TestC2OTAAmendmentAndCancelRespectLiveFilingClaimPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('c2-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Unit C2', 1, 'c2-u1', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'c2-prop', 'c2-rt', 'c2-rp', 'active', $3, $3)`, ownerID, aptID, nowStr); err != nil {
		t.Fatal(err)
	}

	store := &PGStore{Pool: pool}
	prov := &recordingBookingProvider{}
	ing := &BookingIngestor{
		ProviderName: "channex",
		Provider:     prov,
		Resolver:     store,
		Writer:       store,
		Exceptions:   store,
		Now:          func() time.Time { return now },
	}

	// 1. Initial booking creation succeeds and ACKs.
	rev1 := BookingRevision{
		ID: "rev-c2-1", BookingID: "bk-c2-1", PropertyID: "c2-prop", Status: "new",
		OTAName: "Booking.com", ArrivalDate: "2027-01-10", DepartureDate: "2027-01-14",
		InsertedAt: "2026-12-09T11:00:00Z",
		Rooms:      []RoomStay{{RoomTypeID: "c2-rt", CheckIn: "2027-01-10", CheckOut: "2027-01-14", Occupancy: Occupancy{Adults: 2}}},
	}
	if err := ing.ProcessRevision(ctx, rev1); err != nil {
		t.Fatalf("rev1: %v", err)
	}
	if len(prov.acked) != 1 || prov.acked[0] != "rev-c2-1" {
		t.Fatalf("acked = %v, want [rev-c2-1]", prov.acked)
	}

	var resID int64
	if err := pool.QueryRow(ctx, `SELECT reservation_id FROM reservation_external_source WHERE external_booking_id = 'bk-c2-1'`).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	var guestID int64
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, submit_state, created_at, updated_at)
		VALUES ($1, 'ready', $2, $2) RETURNING id`, resID, nowStr).Scan(&guestID); err != nil {
		t.Fatal(err)
	}

	// 2. Commit a durable submission_claim (simulating UbyPort filing in flight).
	claimedAt := float64(now.UnixNano()) / 1e9
	if _, err := pool.Exec(ctx, `INSERT INTO submission_claim (guest_id, claim_token, claimed_at)
		VALUES ($1, 'tok-live', $2)`, guestID, claimedAt); err != nil {
		t.Fatal(err)
	}

	// 3. OTA amendment AND cancellation must both return ErrFilingClaimInFlight and NOT ACK!
	revAmend := BookingRevision{
		ID: "rev-c2-2", BookingID: "bk-c2-1", PropertyID: "c2-prop", Status: "modified",
		OTAName: "Booking.com", ArrivalDate: "2027-01-11", DepartureDate: "2027-01-15",
		InsertedAt: "2026-12-09T11:30:00Z",
		Rooms:      []RoomStay{{RoomTypeID: "c2-rt", CheckIn: "2027-01-11", CheckOut: "2027-01-15", Occupancy: Occupancy{Adults: 2}}},
	}
	if err := ing.ProcessRevision(ctx, revAmend); !errors.Is(err, ErrFilingClaimInFlight) {
		t.Fatalf("amend during live claim err = %v, want ErrFilingClaimInFlight", err)
	}
	revCancel := BookingRevision{
		ID: "rev-c2-3", BookingID: "bk-c2-1", PropertyID: "c2-prop", Status: "cancelled",
		OTAName: "Booking.com", ArrivalDate: "2027-01-10", DepartureDate: "2027-01-14",
		InsertedAt: "2026-12-09T11:45:00Z",
		Rooms:      []RoomStay{{RoomTypeID: "c2-rt", CheckIn: "2027-01-10", CheckOut: "2027-01-14", IsCancelled: true}},
	}
	if err := ing.ProcessRevision(ctx, revCancel); !errors.Is(err, ErrFilingClaimInFlight) {
		t.Fatalf("cancel during live claim err = %v, want ErrFilingClaimInFlight", err)
	}
	if len(prov.acked) != 1 {
		t.Fatalf("provider was ACKed during live claim: %v", prov.acked)
	}
	var dateFrom, status string
	if err := pool.QueryRow(ctx, `SELECT date_from, status FROM reservation WHERE id = $1`, resID).Scan(&dateFrom, &status); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2027-01-10" || status != "active" {
		t.Fatalf("reservation mutated during live claim: date_from=%s status=%s", dateFrom, status)
	}

	// 4. Filing fails and releases its claim -> replaying revAmend now applies cleanly and ACKs!
	if _, err := pool.Exec(ctx, `DELETE FROM submission_claim WHERE guest_id = $1`, guestID); err != nil {
		t.Fatal(err)
	}
	if err := ing.ProcessRevision(ctx, revAmend); err != nil {
		t.Fatalf("replay amend after claim released: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT date_from, status FROM reservation WHERE id = $1`, resID).Scan(&dateFrom, &status); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2027-01-11" || status != "active" {
		t.Fatalf("reservation after recovered amend: date_from=%s status=%s", dateFrom, status)
	}
	if len(prov.acked) != 2 || prov.acked[1] != "rev-c2-2" {
		t.Fatalf("acked after recovered amend = %v", prov.acked)
	}

	// 5. Filing succeeds (guest becomes 'sent') -> cancellation now records pms_filed_stay_changed
	//    without mutating the filed reservation dates/status!
	if _, err := pool.Exec(ctx, `UPDATE guest SET submit_state = 'sent' WHERE id = $1`, guestID); err != nil {
		t.Fatal(err)
	}
	if err := ing.ProcessRevision(ctx, revCancel); err != nil {
		t.Fatalf("cancel after filed: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT date_from, status FROM reservation WHERE id = $1`, resID).Scan(&dateFrom, &status); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2027-01-11" || status != "active" {
		t.Fatalf("filed reservation was mutated by cancel: date_from=%s status=%s", dateFrom, status)
	}
	var exCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_exception WHERE owner_user_id = $1 AND code = 'pms_filed_stay_changed'`, ownerID).Scan(&exCount); err != nil {
		t.Fatal(err)
	}
	if exCount == 0 {
		t.Fatalf("expected pms_filed_stay_changed exception after filed cancellation")
	}
}

// TestC3UnsupportedRoomTopologyQuarantinedBeforeAckPG covers matrix B04 & B05:
//   - Multi-room booking, room-type mismatch, and differing room dates are
//     durably quarantined in pms_unmapped_revision with a critical exception
//     and NEVER acknowledged or inserted as a partial single-unit stay.
func TestC3UnsupportedRoomTopologyQuarantinedBeforeAckPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)

	var ownerID, aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('c3-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Unit C3', 1, 'c3-u1', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'c3-prop', 'c3-rt-expected', 'c3-rp', 'active', $3, $3)`, ownerID, aptID, nowStr); err != nil {
		t.Fatal(err)
	}

	store := &PGStore{Pool: pool}
	prov := &recordingBookingProvider{}
	ing := &BookingIngestor{
		ProviderName: "channex",
		Provider:     prov,
		Resolver:     store,
		Writer:       store,
		Exceptions:   store,
		Now:          func() time.Time { return now },
	}

	cases := []struct {
		name string
		rev  BookingRevision
	}{
		{
			name: "two_active_rooms",
			rev: BookingRevision{
				ID: "rev-c3-multi", BookingID: "bk-c3-multi", PropertyID: "c3-prop", Status: "new",
				ArrivalDate: "2027-02-01", DepartureDate: "2027-02-04",
				Rooms: []RoomStay{
					{RoomTypeID: "c3-rt-expected", CheckIn: "2027-02-01", CheckOut: "2027-02-04"},
					{RoomTypeID: "c3-rt-expected", CheckIn: "2027-02-01", CheckOut: "2027-02-04"},
				},
			},
		},
		{
			name: "partial_room_cancellation",
			rev: BookingRevision{
				ID: "rev-c3-part", BookingID: "bk-c3-part", PropertyID: "c3-prop", Status: "modified",
				ArrivalDate: "2027-02-05", DepartureDate: "2027-02-08",
				Rooms: []RoomStay{
					{RoomTypeID: "c3-rt-expected", CheckIn: "2027-02-05", CheckOut: "2027-02-08", IsCancelled: false},
					{RoomTypeID: "c3-rt-expected", CheckIn: "2027-02-05", CheckOut: "2027-02-08", IsCancelled: true},
				},
			},
		},
		{
			name: "mismatched_room_type",
			rev: BookingRevision{
				ID: "rev-c3-rt", BookingID: "bk-c3-rt", PropertyID: "c3-prop", Status: "new",
				ArrivalDate: "2027-02-10", DepartureDate: "2027-02-12",
				Rooms: []RoomStay{{RoomTypeID: "c3-rt-other", CheckIn: "2027-02-10", CheckOut: "2027-02-12"}},
			},
		},
		{
			name: "differing_room_dates",
			rev: BookingRevision{
				ID: "rev-c3-dates", BookingID: "bk-c3-dates", PropertyID: "c3-prop", Status: "new",
				ArrivalDate: "2027-02-14", DepartureDate: "2027-02-18",
				Rooms: []RoomStay{{RoomTypeID: "c3-rt-expected", CheckIn: "2027-02-15", CheckOut: "2027-02-18"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ing.ProcessRevision(ctx, tc.rev)
			if !errors.Is(err, ErrUnsupportedRoomTopology) {
				t.Fatalf("ProcessRevision(%s) err = %v, want ErrUnsupportedRoomTopology", tc.name, err)
			}
		})
	}
	if len(prov.acked) != 0 {
		t.Fatalf("unsupported revisions must never be ACKed, got acked=%v", prov.acked)
	}
	var resCount, quarantinedCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = $1`, aptID).Scan(&resCount)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_unmapped_revision WHERE external_property_id = 'c3-prop' AND resolved_at IS NULL`).Scan(&quarantinedCount)
	if resCount != 0 {
		t.Fatalf("reservation count = %d, want 0", resCount)
	}
	if quarantinedCount != len(cases) {
		t.Fatalf("quarantined count = %d, want %d", quarantinedCount, len(cases))
	}
}
