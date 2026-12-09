package retention

import (
	"context"
	"testing"
	"time"
)

func TestHostActionToken24hRetentionPG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	today := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	var owner1 int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('ret-tok-1@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&owner1); err != nil {
		t.Fatal(err)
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
	if drySum, err := PurgePMSData(ctx, pool, today, true, &owner1); err != nil || drySum.HostActionTokens != 2 {
		t.Fatalf("dry PurgePMSData host_action_token = (%+v, %v), want HostActionTokens=2", drySum, err)
	}
	if sum1, err := PurgePMSData(ctx, pool, today, false, &owner1); err != nil || sum1.HostActionTokens != 2 {
		t.Fatalf("PurgePMSData host_action_token = (%+v, %v), want HostActionTokens=2", sum1, err)
	}
	var tokensLeft int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM host_action_token`).Scan(&tokensLeft); err != nil || tokensLeft != 1 {
		t.Fatalf("remaining host_action_token = %d err=%v, want 1", tokensLeft, err)
	}
}
