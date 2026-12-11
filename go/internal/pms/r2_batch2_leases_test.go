package pms

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestStaleWorkerCannotOverwriteReclaimedARIOrWebhookLease verifies against
// real migrated Postgres 17 that after a lease expires and worker B reclaims
// the row, stale worker A's MarkSynced / Retry / MarkWebhookDone are rejected.
func TestStaleWorkerCannotOverwriteReclaimedARIOrWebhookLease(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerID, aptID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('lease-test@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, 'Lease Flat', 1, 'tok-lease', '111111', '2026-01-01T00:00:00Z') RETURNING id`, ownerID,
	).Scan(&aptID); err != nil {
		t.Fatal(err)
	}

	workerA := &PGStore{Pool: pool, ClaimToken: "worker-A"}
	workerB := &PGStore{Pool: pool, ClaimToken: "worker-B"}

	now := time.Now().UTC()
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'ext-r2', 'rt', 'rp', 'active', $3, $3)`,
		aptID, ownerID, stamp(now),
	); err != nil {
		t.Fatal(err)
	}
	var outboxID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO pms_ari_outbox (owner_user_id, apartment_id, kind, payload_json, state, attempts, available_at, created_at)
		 VALUES ($1, $2, 'availability', '[]', 'pending', 0, $3, $3) RETURNING id`,
		ownerID, aptID, stamp(now),
	).Scan(&outboxID); err != nil {
		t.Fatal(err)
	}

	// Worker A claims row; then lease expires and Worker B reclaims it!
	claimedA, err := workerA.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil || len(claimedA) != 1 {
		t.Fatalf("worker A claim: %v %v", claimedA, err)
	}
	// Simulate lease expiry in the past; worker B reclaims.
	if _, err := workerB.Pending(ctx, now.Add(5*time.Minute), 10); err != nil {
		t.Fatal(err)
	}
	claimedB, err := workerB.MarkPushing(ctx, []int64{outboxID}, now)
	if err != nil || len(claimedB) != 1 {
		t.Fatalf("worker B reclaim: %v %v", claimedB, err)
	}
	// Stale worker A MUST be rejected on MarkSynced and Retry!
	if err := workerA.MarkSynced(ctx, []int64{outboxID}, now, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale worker A MarkSynced succeeded: err=%v, want ErrNotFound", err)
	}
	if err := workerA.Retry(ctx, outboxID, 1, now, "stale"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale worker A Retry succeeded: err=%v, want ErrNotFound", err)
	}
	// Active owner worker B succeeds!
	if err := workerB.MarkSynced(ctx, []int64{outboxID}, now, true); err != nil {
		t.Fatalf("active worker B MarkSynced failed: %v", err)
	}

	// Same fencing proof for pms_webhook_inbox!
	if err := workerA.EnqueueWebhookEvent(ctx, "channex", WebhookEvent{Event: "booking_new", PropertyID: "p1", ObjectID: "rev-99"}, now); err != nil {
		t.Fatal(err)
	}
	itemsA, err := workerA.ClaimPendingWebhooks(ctx, now, 5)
	if err != nil || len(itemsA) != 1 {
		t.Fatalf("webhook claim A: %+v %v", itemsA, err)
	}
	itemsB, err := workerB.ClaimPendingWebhooks(ctx, now.Add(5*time.Minute), 5)
	if err != nil || len(itemsB) != 1 {
		t.Fatalf("webhook reclaim B: %+v %v", itemsB, err)
	}
	if err := workerA.MarkWebhookDone(ctx, itemsA[0].ID, itemsA[0].LeaseToken, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale worker A MarkWebhookDone succeeded: err=%v, want ErrNotFound", err)
	}
	if err := workerB.MarkWebhookDone(ctx, itemsB[0].ID, itemsB[0].LeaseToken, now); err != nil {
		t.Fatalf("active worker B MarkWebhookDone failed: %v", err)
	}
}
