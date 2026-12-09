package billing

import (
	"context"
	"testing"
	"time"
)

func TestStartUltraTrialPreservesLongerCoreTrialAndBlocksReplayPG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	seedOwner := func(username, plan, status, trialEnd string) int64 {
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username,
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO billing_account (owner_user_id, plan, status, trial_started_at, trial_ends_at, updated_at)
			 VALUES ($1, $2, $3, '2026-12-01', $4, '2026-12-09T09:00:00Z')`,
			id, plan, status, trialEnd,
		); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// 1. Existing longer Core trial (ends 2027-01-15 > 14d window 2026-12-23) must NOT be shortened.
	longOwner := seedOwner("long-core@example.test", "standard", "trialing", "2027-01-15")
	endLong, moved, err := StartUltraTrialWithEnd(ctx, pool, longOwner, now)
	if err != nil || !moved || endLong != "2027-01-15" {
		t.Fatalf("longer Core trial: end=%q moved=%v err=%v, want 2027-01-15 true nil", endLong, moved, err)
	}

	// 2. Active Core host gets 14-day Ultra trial, and cannot re-trigger it after downgrading.
	activeOwner := seedOwner("active-core@example.test", "standard", "active", "")
	if used, err := HasUsedUltraTrial(ctx, pool, activeOwner); err != nil || used {
		t.Fatalf("before trial HasUsedUltraTrial = (%v, %v), want false", used, err)
	}
	endActive, moved, err := StartUltraTrialWithEnd(ctx, pool, activeOwner, now)
	if err != nil || !moved || endActive != "2026-12-23" {
		t.Fatalf("active Core trial: end=%q moved=%v err=%v, want 2026-12-23 true nil", endActive, moved, err)
	}
	if used, err := HasUsedUltraTrial(ctx, pool, activeOwner); err != nil || !used {
		t.Fatalf("after trial HasUsedUltraTrial = (%v, %v), want true", used, err)
	}
	// Simulate downgrade back to active standard; second trial attempt must be refused.
	if _, err := pool.Exec(ctx, `UPDATE billing_account SET plan = 'standard', status = 'active' WHERE owner_user_id = $1`, activeOwner); err != nil {
		t.Fatal(err)
	}
	if _, reMoved, err := StartUltraTrialWithEnd(ctx, pool, activeOwner, now.AddDate(0, 1, 0)); err != nil || reMoved {
		t.Fatalf("repeat Ultra trial: moved=%v err=%v, want false nil", reMoved, err)
	}
}
