package pms

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// TestM3PooledSiblingOutboxAndCategoryMovePG covers matrix B06 & B07:
//   - Sibling B has no direct pms_property_map row, sharing a space category
//     with mapped sibling A.
//   - Local availability enqueue on sibling B beyond day 30 resolves the
//     canonical category provider target and inserts a durable pms_ari_outbox row.
//   - Moving sibling B to another category atomically updates both pools' outbox.
func TestM3PooledSiblingOutboxAndCategoryMovePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	farDay := now.AddDate(0, 0, 45).Format(time.DateOnly) // beyond day 30

	store := &PGStore{Pool: pool}
	var ownerID, aptA, aptB, aptC int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m3-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	cat1, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "m3-prop-1", ExternalRoomTypeID: "m3-rt-1",
		Title: "Pool 1", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	cat2, err := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "m3-prop-2", ExternalRoomTypeID: "m3-rt-2",
		Title: "Pool 2", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Mapped A', 1, 'm3-a', $2, $3) RETURNING id`, ownerID, cat1, nowStr).Scan(&aptA)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unmapped Sibling B', 1, 'm3-b', $2, $3) RETURNING id`, ownerID, cat1, nowStr).Scan(&aptB)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Pool2 C', 1, 'm3-c', $2, $3) RETURNING id`, ownerID, cat2, nowStr).Scan(&aptC)

	// Only aptA has a direct pms_property_map row; aptB has NO direct map.
	_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'm3-prop-1', 'm3-rt-1', 'm3-rp-1', 'active', $3, $3)`, ownerID, aptA, nowStr)

	var planB int64
	if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
		VALUES ($1, $2, 'Flex B', 'CZK', '', 100000, 1, true, 'flexible', $3, $3) RETURNING id`, ownerID, aptB, nowStr).Scan(&planB); err != nil {
		t.Fatal(err)
	}
	// Block sibling B on farDay (day +45) and enqueue availability.
	m2Block(t, pool, ownerID, aptB, planB, farDay)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := LockApartmentInventoryTx(ctx, tx, aptB); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, aptB, "channex", map[string]struct{}{farDay: {}}, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND kind = 'availability' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&payload); err != nil {
		t.Fatalf("expected outbox row for unmapped sibling B: %v", err)
	}
	var updates []AvailabilityUpdate
	if err := json.Unmarshal([]byte(payload), &updates); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || updates[0].PropertyID != "m3-prop-1" || updates[0].RoomTypeID != "m3-rt-1" || updates[0].DateFrom != farDay || updates[0].Availability != 1 {
		t.Fatalf("unexpected sibling B outbox update: %+v (want prop=m3-prop-1 rt=m3-rt-1 day=%s avail=1)", updates, farDay)
	}

	// Move sibling B from cat1 to cat2 -> must enqueue outbox updates for BOTH cat2 and cat1!
	var beforeCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_ari_outbox WHERE owner_user_id = $1 AND kind = 'availability'`, ownerID).Scan(&beforeCount)
	if err := store.SetApartmentSpaceCategory(ctx, ownerID, aptB, &cat2); err != nil {
		t.Fatalf("SetApartmentSpaceCategory: %v", err)
	}
	var afterCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_ari_outbox WHERE owner_user_id = $1 AND kind = 'availability'`, ownerID).Scan(&afterCount)
	if afterCount < beforeCount+2 {
		t.Fatalf("expected outbox updates for both old and new categories, before=%d after=%d", beforeCount, afterCount)
	}
}

// TestM4ReassignmentBlocksCategoryTransferAndScopedSourcePG covers matrix A08 & B08:
//   - Rejects assignment to a calendar-blocked unit (ErrUnitBlocked).
//   - Rejects stale/out-of-scope source inside the write transaction (ErrForbidden)
//     without emitting audit or outbox rows.
//   - Transfers reservation.space_category_id cleanly on cross-category move so
//     neither pool double-counts the stay.
func TestM4ReassignmentBlocksCategoryTransferAndScopedSourcePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)

	store := &PGStore{Pool: pool}
	var ownerID, aptA, aptB, aptC int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m4-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	cat1, _ := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "m4-p1", ExternalRoomTypeID: "m4-r1",
		Title: "Cat 1", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	cat2, _ := store.CreateSpaceCategory(ctx, SpaceCategory{
		OwnerUserID: ownerID, Provider: "channex",
		ExternalPropertyID: "m4-p2", ExternalRoomTypeID: "m4-r2",
		Title: "Cat 2", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unit A', 1, 'm4-a', $2, $3) RETURNING id`, ownerID, cat1, nowStr).Scan(&aptA)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unit B Blocked', 1, 'm4-b', $2, $3) RETURNING id`, ownerID, cat1, nowStr).Scan(&aptB)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, space_category_id, created_at)
		VALUES ($1, 'Unit C Cat2', 1, 'm4-c', $2, $3) RETURNING id`, ownerID, cat2, nowStr).Scan(&aptC)

	var resID int64
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, space_category_id, source, uid, date_from, date_to, summary, status, unit_assignment_state, assigned_unit_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'channex:m4-1', '2027-02-10', '2027-02-13', 'BDC', 'active', 'assigned', $3, $3, $3) RETURNING id`,
		aptA, cat1, nowStr).Scan(&resID)

	var planB int64
	if err := pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
		VALUES ($1, $2, 'Flex B', 'CZK', '', 100000, 1, true, 'flexible', $3, $3) RETURNING id`, ownerID, aptB, nowStr).Scan(&planB); err != nil {
		t.Fatal(err)
	}
	// Block aptB on 2027-02-11 -> move to aptB must fail with ErrUnitBlocked!
	m2Block(t, pool, ownerID, aptB, planB, "2027-02-11")
	if err := AssignReservationUnitScoped(ctx, pool, ownerID, resID, aptB, ownerID, "owner", nil, now); !errors.Is(err, ErrUnitBlocked) {
		t.Fatalf("move to blocked unit err = %v, want ErrUnitBlocked", err)
	}

	// Scoped member allowed only [aptB, aptC] cannot move a stay currently on aptA (ErrForbidden)!
	if err := AssignReservationUnitScoped(ctx, pool, ownerID, resID, aptC, ownerID, "scoped", []int64{aptB, aptC}, now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("out-of-scope source move err = %v, want ErrForbidden", err)
	}
	var auditCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit WHERE owner_user_id = $1 AND action = 'pms_reservation_unit_assigned'`, ownerID).Scan(&auditCount)
	if auditCount != 0 {
		t.Fatalf("audit rows written on rejected move: %d, want 0", auditCount)
	}

	// Owner moves stay from aptA (cat1) to aptC (cat2) -> reservation.space_category_id updates to cat2,
	// so cat1 has 1 free unit (aptA) and cat2 has 0 free units (aptC occupied)!
	if err := AssignReservationUnitScoped(ctx, pool, ownerID, resID, aptC, ownerID, "owner", nil, now); err != nil {
		t.Fatalf("cross-category move A->C: %v", err)
	}
	var newCatID int64
	_ = pool.QueryRow(ctx, `SELECT space_category_id FROM reservation WHERE id = $1`, resID).Scan(&newCatID)
	if newCatID != cat2 {
		t.Fatalf("reservation.space_category_id = %d, want cat2=%d", newCatID, cat2)
	}
	tx, _ := pool.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	availCat1, err := computePooledAvailabilityTx(ctx, tx, ownerID, cat1, "2027-02-11")
	if err != nil {
		t.Fatal(err)
	}
	availCat2, err := computePooledAvailabilityTx(ctx, tx, ownerID, cat2, "2027-02-11")
	if err != nil {
		t.Fatal(err)
	}
	if availCat1 != 1 || availCat2 != 0 {
		t.Fatalf("pooled availability after move A(cat1)->C(cat2) on 2027-02-11: cat1=%d cat2=%d, want cat1=1 cat2=0", availCat1, availCat2)
	}
}
