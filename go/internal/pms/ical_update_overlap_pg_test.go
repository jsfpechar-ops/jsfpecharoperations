package pms

import (
	"context"
	"testing"
)

func TestUpsertDateMoveRaisesIcalOverlapPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ical-move@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Move Flat', 1, 'mv-ical', '654321', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'ical', 'ical-move-1', '2026-12-20', '2026-12-22', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		aptID,
	); err != nil {
		t.Fatal(err)
	}
	countOverlaps := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_exception WHERE owner_user_id = $1 AND apartment_id = $2 AND code = 'pms_ical_overlap'`, ownerID, aptID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	rev := BookingRevision{
		ID: "mv-rev-1", BookingID: "bk-move", PropertyID: "ext-move", Status: "new", OTAName: "BookingCom",
		ArrivalDate: "2026-12-01", DepartureDate: "2026-12-03", InsertedAt: "2026-12-08T08:00:00Z",
		Customer: GuestContact{Mail: "move@example.com", Country: "CZ"},
		Rooms:    []RoomStay{{Occupancy: Occupancy{Adults: 1}}},
	}
	in := BookingInput{OwnerUserID: ownerID, ApartmentID: aptID, Provider: "channex", Revision: rev}
	if err := store.UpsertFromRevision(ctx, in); err != nil {
		t.Fatalf("insert revision: %v", err)
	}
	if n := countOverlaps(); n != 0 {
		t.Fatalf("pms_ical_overlap after non-overlapping insert = %d, want 0", n)
	}

	moved := rev
	moved.ID = "mv-rev-2"
	moved.ArrivalDate = "2026-12-21"
	moved.DepartureDate = "2026-12-23"
	in.Revision = moved
	if err := store.UpsertFromRevision(ctx, in); err != nil {
		t.Fatalf("date-move revision: %v", err)
	}
	if n := countOverlaps(); n != 1 {
		t.Fatalf("pms_ical_overlap after date move = %d, want 1", n)
	}
}
