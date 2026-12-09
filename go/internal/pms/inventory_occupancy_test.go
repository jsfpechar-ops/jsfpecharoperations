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
