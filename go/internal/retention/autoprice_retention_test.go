package retention

import (
	"context"
	"testing"
	"time"
)

func TestAutopriceSnapshotCutoffIs90DaysBack(t *testing.T) {
	today := time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC)
	want := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	if got := autopriceSnapshotCutoff(today); !got.Equal(want) {
		t.Fatalf("cutoff = %s, want %s", got, want)
	}
}

func TestAutopriceSnapshot90dAndHostActionToken24hRetentionPG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	today := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	var owner1, owner2 int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ret-ap-1@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&owner1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ret-ap-2@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&owner2); err != nil {
		t.Fatal(err)
	}

	// Seed old (> 90d) and fresh (< 90d) pms_autoprice_snapshot rows across 2 tenants.
	oldSnap := today.AddDate(0, 0, -95)
	freshSnap := today.AddDate(0, 0, -10)
	if _, err := pool.Exec(ctx, `INSERT INTO pms_autoprice_snapshot (tenant_id, apartment_id, stay_date, price_czk, computed_at) VALUES
		($1, 101, '2026-09-01', 2000, $3),
		($1, 101, '2026-12-01', 2500, $4),
		($2, 202, '2026-09-01', 2100, $3)`,
		owner1, owner2, oldSnap, freshSnap,
	); err != nil {
		t.Fatal(err)
	}

	// Dry-run reports 1 for owner1 without deleting.
	drySum, err := PurgePMSData(ctx, pool, today, true, &owner1)
	if err != nil || drySum.AutopriceSnapshots != 1 {
		t.Fatalf("dry PurgePMSData(owner1) = %+v err=%v, want AutopriceSnapshots=1", drySum, err)
	}
	// Live run for owner1 removes only owner1's old snapshot.
	sum1, err := PurgePMSData(ctx, pool, today, false, &owner1)
	if err != nil || sum1.AutopriceSnapshots != 1 {
		t.Fatalf("live PurgePMSData(owner1) = %+v err=%v, want AutopriceSnapshots=1", sum1, err)
	}
	var remaining int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_autoprice_snapshot`).Scan(&remaining); err != nil || remaining != 2 {
		t.Fatalf("remaining snapshots after owner1 purge = %d err=%v, want 2 (owner1 fresh + owner2 old)", remaining, err)
	}

	// Seed host_action_token rows: 1 expired > 24h ago, 1 used > 24h ago, 1 active fresh.
	oldAt := today.Add(-36 * time.Hour)
	freshExp := today.Add(12 * time.Hour)
	if _, err := pool.Exec(ctx, `INSERT INTO host_action_token (token_hash, tenant_id, action_kind, target_id, expires_at, used_at, created_at) VALUES
		('hash-expired-old', $1, 'leon_send_draft', 't1', $2, NULL, $2),
		('hash-used-old', $1, 'ubyport_retry', 't2', $3, $2, $2),
		('hash-fresh', $1, 'cleaner_release_pin', 't3', $3, NULL, $4)`,
		owner1, oldAt, freshExp, today,
	); err != nil {
		t.Fatal(err)
	}
	rDry := &runner{pool: pool, now: today, dry: true}
	if n, err := stepHostActionTokens(ctx, rDry); err != nil || n != 2 {
		t.Fatalf("dry stepHostActionTokens = (%d, %v), want (2, nil)", n, err)
	}
	if sum1, err := PurgePMSData(ctx, pool, today, false, &owner1); err != nil || sum1.HostActionTokens != 2 {
		t.Fatalf("PurgePMSData host_action_token = (%+v, %v), want HostActionTokens=2", sum1, err)
	}
	var tokensLeft int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM host_action_token`).Scan(&tokensLeft); err != nil || tokensLeft != 1 {
		t.Fatalf("remaining host_action_token = %d err=%v, want 1", tokensLeft, err)
	}
}
