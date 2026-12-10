package pms

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestIgnoredStayDoesNotOccupyAvailability: marking a stay ignored (same as
// double-booking resolution) must reopen those nights on Channex. Counting
// any non-cancelled row would leave the unit blocked after the host ignores
// a ghost booking.
func TestIgnoredStayDoesNotOccupyAvailability(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('inv-ignored@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Ignored Flat', 1, 'tok-ign', '123456', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if err := (&PGStore{Pool: pool}).UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-ign", ExternalRoomTypeID: "rt-ign", ExternalRatePlanID: "rp-ign",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	d1 := now.AddDate(0, 0, 8).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 10).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'ical', 'ign-uid', $2, $3, 'ignored', $4, $4)`,
		aptID, d1, d2, ts,
	); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	daySet := map[string]struct{}{}
	CollectNightRange(daySet, d1, d2, now.Format(time.DateOnly))
	if err := LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptID, "channex", daySet, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE apartment_id = $1 ORDER BY id DESC LIMIT 1`, aptID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var ups []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payload), &ups); err != nil || len(ups) != 1 || ups[0].Availability != 1 {
		t.Fatalf("ignored stay still occupied the unit: %s", payload)
	}
}

// TestArchivedStayDoesNotOccupyAvailability: archived rows must not reduce OTA
// availability even when status is still active — otherwise the host cannot
// reopen the unit after archiving a duplicate or mistaken booking.
func TestArchivedStayDoesNotOccupyAvailability(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('inv-arch@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Archived Flat', 1, 'tok-arch', '123456', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if err := (&PGStore{Pool: pool}).UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptID, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-arch", ExternalRoomTypeID: "rt-arch", ExternalRatePlanID: "rp-arch",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	d1 := now.AddDate(0, 0, 12).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 14).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, archived_at, created_at, updated_at)
		 VALUES ($1, 'manual', 'arch-uid', $2, $3, 'active', $4, $4, $4)`,
		aptID, d1, d2, ts,
	); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	daySet := map[string]struct{}{}
	CollectNightRange(daySet, d1, d2, now.Format(time.DateOnly))
	if err := LockApartmentInventoryTx(ctx, tx, aptID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptID, "channex", daySet, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE apartment_id = $1 ORDER BY id DESC LIMIT 1`, aptID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var ups []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payload), &ups); err != nil || len(ups) != 1 || ups[0].Availability != 1 {
		t.Fatalf("archived stay still blocked Channex nights: %s", payload)
	}
}

// TestGroupingCategoryDoesNotPoolIndependentListings: /calendar/pricing creates
// title-only space categories with no canonical Channex room type. Hosts use
// them to group independently mapped listings on the calendar. Occupancy on
// unit A must close only A's listing (availability 0), not push pooled
// leftover capacity (1 of 2) onto A or a sibling room type.
func TestGroupingCategoryDoesNotPoolIndependentListings(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	var ownerID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('inv-group@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	catID, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Title: "Old Town", CreatedAt: ts, UpdatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}
	insertUnit := func(name, token string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at, space_category_id)
			 VALUES ($1, $2, 1, $3, '123456', '2026-01-01T00:00:00Z', $4) RETURNING id`,
			ownerID, name, token, catID,
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	aptA := insertUnit("Unit A", "tok-ga")
	aptB := insertUnit("Unit B", "tok-gb")
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptA, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-ga", ExternalRoomTypeID: "rt-ga", ExternalRatePlanID: "rp-ga",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertPropertyMap(ctx, PropertyMapRecord{
		ApartmentID: aptB, OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "ext-gb", ExternalRoomTypeID: "rt-gb", ExternalRatePlanID: "rp-gb",
		Status: "active", CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	d1 := now.AddDate(0, 0, 20).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 22).Format(time.DateOnly)
	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, created_at, updated_at)
		 VALUES ($1, 'channex', 'group-a', $2, $3, 'active', $4, $4)`,
		aptA, d1, d2, ts,
	); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	availA, err := ComputeEffectiveAvailabilityForApartmentTx(ctx, tx, ownerID, aptA, d1)
	if err != nil {
		t.Fatal(err)
	}
	availB, err := ComputeEffectiveAvailabilityForApartmentTx(ctx, tx, ownerID, aptB, d1)
	if err != nil {
		t.Fatal(err)
	}
	if availA != 0 || availB != 1 {
		t.Fatalf("grouping category pooled independent listings: A=%d B=%d, want A=0 B=1", availA, availB)
	}
	daySet := map[string]struct{}{}
	CollectNightRange(daySet, d1, d2, now.Format(time.DateOnly))
	if err := LockApartmentInventoryTx(ctx, tx, aptA); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptA, "channex", daySet, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE apartment_id = $1 ORDER BY id DESC LIMIT 1`, aptA).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var pushed []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payload), &pushed); err != nil || len(pushed) == 0 {
		t.Fatalf("outbox payload: %s", payload)
	}
	for _, u := range pushed {
		if u.PropertyID != "ext-ga" || u.RoomTypeID != "rt-ga" {
			t.Fatalf("pushed to sibling or pooled room type: %+v", u)
		}
		if u.DateFrom == d1 && u.Availability != 0 {
			t.Fatalf("occupied listing still showed availability %d: %s", u.Availability, payload)
		}
	}
}
