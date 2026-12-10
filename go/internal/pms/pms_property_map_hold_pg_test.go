package pms

import (
	"context"
	"testing"
	"time"
)

func TestPendingSkipsHeldPropertyMapPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var ownerID, heldAptID, freeAptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('hold-pending@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []struct {
		ptr  *int64
		name string
	}{{&heldAptID, "Held Flat"}, {&freeAptID, "Free Flat"}} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
			 VALUES ($1, $2, 1, $2, '111222', '2026-01-01T00:00:00Z') RETURNING id`,
			ownerID, dst.name,
		).Scan(dst.ptr); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []struct {
		apt    int64
		ext    string
		status string
	}{{heldAptID, "ext-held", "error"}, {freeAptID, "ext-free", "active"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
			VALUES ($1, $2, 'channex', $3, 'rt', 'rp', $4, $5, $5)`,
			m.apt, ownerID, m.ext, m.status, stamp(now)); err != nil {
			t.Fatal(err)
		}
	}
	for _, apt := range []int64{heldAptID, freeAptID} {
		if _, err := pool.Exec(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json, state, attempts, available_at, created_at)
			VALUES ($1, $2, 'availability', '[]', 'pending', 0, $3, $3)`, ownerID, apt, stamp(now)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.Pending(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ApartmentID == heldAptID {
			t.Fatalf("Pending claimed a row for a held (error) property map")
		}
	}
	if len(rows) != 1 || rows[0].ApartmentID != freeAptID {
		t.Fatalf("Pending rows = %d, want only the active apartment", len(rows))
	}
}

func seedMarkPushingFixture(t *testing.T, ctx context.Context, username, status string, at time.Time) int64 {
	t.Helper()
	pool := pmsTestPool(t)
	var ownerID, aptID, outboxID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, $2, 1, $2, '333444', '2026-01-01T00:00:00Z') RETURNING id`,
		ownerID, username,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-claim', 'rt', 'rp', $3, $4, $4)`, aptID, ownerID, status, stamp(at)); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json, state, attempts, available_at, created_at)
		VALUES ($1, $2, 'availability', '[]', 'pending', 0, $3, $3) RETURNING id`, ownerID, aptID, stamp(at)).Scan(&outboxID); err != nil {
		t.Fatal(err)
	}
	return outboxID
}

func TestMarkPushingRefusesHeldMapPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "hold-claim"}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, "mp-held@example.com", "error", now)
	claimed, err := store.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("MarkPushing claimed %v for a held (error) property map", claimed)
	}
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "pending" {
		t.Fatalf("held row state = %q, want pending", state)
	}
}

func TestMarkPushingRefusesStaleListPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "stale-claim"}
	listedAt := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, "mp-stale@example.com", "active", listedAt)
	if _, err := pool.Exec(ctx, `UPDATE pms_property_map SET updated_at = $1
		WHERE apartment_id = (SELECT apartment_id FROM pms_ari_outbox WHERE id = $2)`, stamp(listedAt.Add(time.Minute)), outboxID); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.MarkPushing(ctx, []int64{outboxID}, listedAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("MarkPushing claimed %v for a map changed after the list was read", claimed)
	}
}
