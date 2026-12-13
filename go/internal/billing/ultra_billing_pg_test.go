package billing

import (
	"context"
	"testing"
	"time"
)

func TestUltraBillingAccountCreatesUnderPlanCheck(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, created_at)
		VALUES (1, 'ultra', 'x', '2026-01-01T00:00:00+00:00')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, billing_interval,
		apartments_billed, addon_ttlock, addon_whitelabel, founder, carry_czk, discount_percent, updated_at)
		VALUES (1, 'active', 'ultra', 'month', 1, 0, 0, 0, 0, 0, '2026-01-01T00:00:00+00:00')`); err != nil {
		t.Fatalf("ultra plan rejected by billing_account_plan_check: %v", err)
	}
	acc, err := Account(ctx, pool, 1)
	if err != nil || acc == nil || acc.Plan != "ultra" {
		t.Fatalf("acc=%+v err=%v", acc, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE billing_account SET plan = 'gold' WHERE owner_user_id = 1`); err == nil {
		t.Fatal("unknown plan accepted; billing_account_plan_check is not active")
	}
}

func TestUltraUpgradeFromMaxViaApplyChange(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, created_at)
		VALUES (1, 'upgrade', 'x', '2026-01-01T00:00:00+00:00')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, billing_interval,
		apartments_billed, addon_ttlock, addon_whitelabel, founder, carry_czk, discount_percent, updated_at)
		VALUES (1, 'active', 'max', 'month', 1, 0, 0, 0, 0, 0, '2026-01-01T00:00:00+00:00')`); err != nil {
		t.Fatal(err)
	}
	today := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	res, err := ApplyChange(ctx, pool, 1, "plan", "ultra", today, true, HostActor)
	if err != nil {
		t.Fatal(err)
	}
	if res.When != "now" || res.PeriodTotalBefore != 229 || res.PeriodTotalAfter != 300 {
		t.Fatalf("result %+v", res)
	}
	acc, err := Account(ctx, pool, 1)
	if err != nil || acc == nil || acc.Plan != "ultra" {
		t.Fatalf("plan after upgrade: acc=%+v err=%v", acc, err)
	}
}

func TestUltraCapabilitiesFailClosedWithoutPMS(t *testing.T) {
	full := Capabilities{HasPMS: true, HasInbox: true, HasARI: true, HasReviews: true}
	cases := []struct {
		name   string
		status string
		env    map[string]string
		want   Capabilities
	}{
		{"active with PMS on", "active", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, full},
		{"active with PMS off", "active", map[string]string{"UBYHOST_PMS_ENABLED": "0"}, Capabilities{}},
		{"paused with PMS on", "paused", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, Capabilities{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ResolveCapabilities("ultra", c.status, "host@example.test", ultraGetenv(c.env))
			if got != c.want {
				t.Fatalf("got %+v want %+v", got, c.want)
			}
		})
	}
}

func ultraGetenv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}
