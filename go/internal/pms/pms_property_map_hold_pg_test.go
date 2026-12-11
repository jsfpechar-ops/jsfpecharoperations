package pms

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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

func seedMarkPushingFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, username, status string, at time.Time) int64 {
	t.Helper()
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
	outboxID := seedMarkPushingFixture(t, ctx, pool, "mp-held@example.com", "error", now)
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
	outboxID := seedMarkPushingFixture(t, ctx, pool, "mp-stale@example.com", "active", listedAt)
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

func TestMarkSyncedEmptyBatchKeepsVerifyingPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "noop-claim"}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, pool, "mp-noop@example.com", "verifying", now)
	claimed, err := store.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim verifying row: %v %v", claimed, err)
	}
	if err := store.MarkSynced(ctx, []int64{outboxID}, now, false); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT pm.status FROM pms_property_map pm
		JOIN pms_ari_outbox o ON o.apartment_id = pm.apartment_id AND o.owner_user_id = pm.owner_user_id
		WHERE o.id = $1`, outboxID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "verifying" {
		t.Fatalf("map status %q after no-op sync, want verifying", status)
	}
}

func seedPooledSiblingsPG(t *testing.T, ctx context.Context, pool *pgxpool.Pool, username string, now time.Time) (ownerID, mappedAptID, unmappedAptID int64) {
	t.Helper()
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var catID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO pms_space_category (owner_user_id, provider, external_property_id, external_room_type_id, title, created_at, updated_at)
		 VALUES ($1, 'channex', 'ext-shared', 'rt-shared', 'Pooled Flats', $2, $2) RETURNING id`,
		ownerID, stamp(now),
	).Scan(&catID); err != nil {
		t.Fatal(err)
	}
	for _, a := range []struct {
		ptr  *int64
		name string
	}{{&mappedAptID, "Pooled Mapped"}, {&unmappedAptID, "Pooled Sibling"}} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at, space_category_id)
			 VALUES ($1, $2, 1, $2, '555666', '2026-01-01T00:00:00Z', $3) RETURNING id`,
			ownerID, a.name, catID,
		).Scan(a.ptr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-shared', 'rt-shared', 'rp', 'active', $3, $3)`, mappedAptID, ownerID, stamp(now)); err != nil {
		t.Fatal(err)
	}
	return ownerID, mappedAptID, unmappedAptID
}

func TestPendingAndClaimFollowCanonicalPooledMapPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ownerID, mappedAptID, unmappedAptID := seedPooledSiblingsPG(t, ctx, pool, "pooled-enqueue@example.com", now)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffectiveAvailabilityTx(ctx, tx, ownerID, unmappedAptID, "channex", map[string]struct{}{"2026-12-11": {}}, now); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pms_ari_outbox WHERE owner_user_id = $1`, ownerID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("outbox rows = %d, want 1", n)
	}
	var outboxID, outboxApt int64
	if err := pool.QueryRow(ctx, `SELECT id, apartment_id FROM pms_ari_outbox WHERE owner_user_id = $1`, ownerID).Scan(&outboxID, &outboxApt); err != nil {
		t.Fatal(err)
	}
	if outboxApt != mappedAptID {
		t.Fatalf("outbox apartment_id = %d, want canonical mapped apartment %d", outboxApt, mappedAptID)
	}

	pending, err := store.Pending(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ID != outboxID {
		t.Fatalf("Pending rows = %d, want the canonical pooled row", len(pending))
	}
	claimed, err := store.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 {
		t.Fatalf("MarkPushing claimed %d rows, want 1", len(claimed))
	}
}

func TestRelocateOrphanedOutboxRowsPG(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	store := &PGStore{Pool: pool}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ownerID, mappedAptID, unmappedAptID := seedPooledSiblingsPG(t, ctx, pool, "pooled-relocate@example.com", now)
	var outboxID int64
	if err := pool.QueryRow(ctx, `INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json, state, attempts, available_at, created_at)
		VALUES ($1, $2, 'availability', '[]', 'pending', 0, $3, $3) RETURNING id`, ownerID, unmappedAptID, stamp(now)).Scan(&outboxID); err != nil {
		t.Fatal(err)
	}

	moved, err := store.RelocateOrphanedOutboxRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if moved != 1 {
		t.Fatalf("first relocation moved %d rows, want 1", moved)
	}
	var aptID int64
	if err := pool.QueryRow(ctx, `SELECT apartment_id FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if aptID != mappedAptID {
		t.Fatalf("relocated apartment_id = %d, want %d", aptID, mappedAptID)
	}
	again, err := store.RelocateOrphanedOutboxRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again != 0 {
		t.Fatalf("second relocation moved %d rows, want 0", again)
	}
	pending, err := store.Pending(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ApartmentID != mappedAptID {
		t.Fatalf("Pending rows = %d after relocation, want the canonical row", len(pending))
	}
	claimed, err := store.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 {
		t.Fatalf("MarkPushing claimed %d rows after relocation, want 1", len(claimed))
	}
}

func mapStatusAndGenPG(t *testing.T, ctx context.Context, pool *pgxpool.Pool, aptID int64) (string, int64) {
	t.Helper()
	var status string
	var gen int64
	if err := pool.QueryRow(ctx, `SELECT status, reconnect_gen FROM pms_property_map WHERE apartment_id = $1`, aptID).Scan(&status, &gen); err != nil {
		t.Fatal(err)
	}
	return status, gen
}

func TestStaleProbeOutcomeIgnoredAfterNewReconnectPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, pool, "gen-probe@example.com", "verifying", now)
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx, `SELECT owner_user_id, apartment_id FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&ownerID, &aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_property_map SET reconnect_gen = 5 WHERE apartment_id = $1`, aptID); err != nil {
		t.Fatal(err)
	}

	if err := store.MarkPropertyMapActiveGen(ctx, ownerID, aptID, 4, now); err != nil {
		t.Fatal(err)
	}
	if status, _ := mapStatusAndGenPG(t, ctx, pool, aptID); status != "verifying" {
		t.Fatalf("stale probe promoted map to %q, want verifying", status)
	}
	if applied, err := store.MarkPropertyMapErrorGen(ctx, ownerID, aptID, 4, "provider refused credentials", now); err != nil || applied {
		t.Fatalf("stale probe error applied=%v err=%v, want no-op", applied, err)
	}
	if status, _ := mapStatusAndGenPG(t, ctx, pool, aptID); status != "verifying" {
		t.Fatalf("stale probe demoted map to %q, want verifying", status)
	}

	if err := store.MarkPropertyMapActiveGen(ctx, ownerID, aptID, 5, now); err != nil {
		t.Fatal(err)
	}
	if status, _ := mapStatusAndGenPG(t, ctx, pool, aptID); status != "active" {
		t.Fatalf("current-gen probe left map %q, want active", status)
	}
}

func TestStalePushOutcomeIgnoredAfterNewReconnectPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "stale-push-claim"}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, pool, "gen-push@example.com", "verifying", now)
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx, `SELECT owner_user_id, apartment_id FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&ownerID, &aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'pushing', claimed_by = $2, claimed_reconnect_gen = 3 WHERE id = $1`, outboxID, store.claimID()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_property_map SET reconnect_gen = 4 WHERE apartment_id = $1`, aptID); err != nil {
		t.Fatal(err)
	}

	if err := store.MarkSynced(ctx, []int64{outboxID}, now, true); err != nil {
		t.Fatal(err)
	}
	if status, _ := mapStatusAndGenPG(t, ctx, pool, aptID); status != "verifying" {
		t.Fatalf("stale push success promoted map to %q, want verifying", status)
	}
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "synced" {
		t.Fatalf("stale push outbox state %q, want synced", state)
	}
}

func TestStalePushFailureReleasesOutboxPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "stale-fail-claim"}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, pool, "gen-fail@example.com", "verifying", now)
	var aptID int64
	if err := pool.QueryRow(ctx, `SELECT apartment_id FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_ari_outbox SET state = 'pushing', claimed_by = $2, claimed_reconnect_gen = 3 WHERE id = $1`, outboxID, store.claimID()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pms_property_map SET reconnect_gen = 4 WHERE apartment_id = $1`, aptID); err != nil {
		t.Fatal(err)
	}

	released, err := store.ReleaseStale(ctx, []int64{outboxID})
	if err != nil {
		t.Fatal(err)
	}
	if len(released) != 1 {
		t.Fatalf("released %d rows, want 1", len(released))
	}
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "pending" {
		t.Fatalf("stale failure outbox state %q, want pending", state)
	}
	if status, _ := mapStatusAndGenPG(t, ctx, pool, aptID); status != "verifying" {
		t.Fatalf("stale failure changed map to %q, want verifying", status)
	}
}

func TestVerifyingMapPromotionPG(t *testing.T) {
	ctx := context.Background()
	pool := pmsTestPool(t)
	store := &PGStore{Pool: pool, ClaimToken: "verify-claim"}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outboxID := seedMarkPushingFixture(t, ctx, pool, "mp-verify@example.com", "verifying", now)
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx, `SELECT owner_user_id, apartment_id FROM pms_ari_outbox WHERE id = $1`, outboxID).Scan(&ownerID, &aptID); err != nil {
		t.Fatal(err)
	}
	maps, err := store.VerifyingPropertyMaps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, m := range maps {
		listed = listed || m.ApartmentID == aptID
	}
	if !listed {
		t.Fatal("VerifyingPropertyMaps did not list the verifying map")
	}
	if err := store.MarkPropertyMapActiveGen(ctx, ownerID, aptID, 0, now); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM pms_property_map WHERE apartment_id = $1`, aptID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Fatalf("map status %q after probe promotion, want active", status)
	}
}
