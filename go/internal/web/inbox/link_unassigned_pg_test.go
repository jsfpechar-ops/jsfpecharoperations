package inbox

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestLinkByExternalBookingNilApartmentWhenUnassigned: a message thread linked to
// a pooled overflow booking held unassigned must not inherit apartment_id (#1470
// RBAC parity with store upsert CASE on unit_assignment_state).
func TestLinkByExternalBookingNilApartmentWhenUnassigned(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)

	var ownerID, aptID, resID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('link-unassigned@ex.test', 'link-unassigned@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Mapped Unit', 1, 'lnk-un', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:bk-un', '2027-05-01', '2027-05-04', 'Airbnb', 'active', 'unassigned', $2, $2) RETURNING id`,
		aptID, nowStr).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-un', 'ABB', $3, $3)`, resID, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}

	store := PGStore{Pool: pool}
	threadID, _, err := store.UpsertFromProviderWithCount(ctx, ownerID, &aptID, "channex",
		pms.MessageThread{ID: "ext-thr-un", BookingID: "", OTAName: "ABB", Title: "Overflow Guest"},
		[]pms.Message{{ID: "m-un", Sender: "guest", Body: "Hello", CreatedAt: nowStr}},
		nowStr,
	)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := store.LinkByExternalBooking(ctx, ownerID, "channex", "ext-thr-un", "bk-un", nowStr)
	if err != nil || !linked {
		t.Fatalf("LinkByExternalBooking: linked=%v err=%v", linked, err)
	}
	thr, err := store.GetThread(ctx, ownerID, threadID)
	if err != nil {
		t.Fatal(err)
	}
	if thr.ReservationID == nil || *thr.ReservationID != resID {
		t.Fatalf("ReservationID=%v, want %d", thr.ReservationID, resID)
	}
	if thr.ApartmentID != nil {
		t.Fatalf("unassigned link set ApartmentID=%d, want nil", *thr.ApartmentID)
	}
}
