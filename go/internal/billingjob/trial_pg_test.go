package billingjob

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestStartTrialIsStandardOnlyPG(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	r := &Runner{Pool: pool}
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	seed := func(i int, plan any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
			fmt.Sprintf("trial-%d@example.test", i),
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO billing_account (owner_user_id, plan, status, updated_at)
			 VALUES ($1, $2, 'trial_pending', '2026-12-09T09:00:00Z')`, id, plan); err != nil {
			t.Fatal(err)
		}
		return id
	}

	cases := []struct {
		name, plan  string
		wantStarted bool
		wantStatus  string
	}{
		{"standard pending starts a trial", "standard", true, "trialing"},
		{"no plan pending starts a trial", "", true, "trialing"},
		{"max pending starts a trial", "max", true, "trialing"},
		{"ultra pending stays pending (no free trial)", "ultra", false, "trial_pending"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var plan any
			if tc.plan != "" {
				plan = tc.plan
			}
			owner := seed(i, plan)
			started, err := r.startTrial(ctx, owner, day)
			if err != nil || started != tc.wantStarted {
				t.Fatalf("startTrial = (%v, %v), want %v", started, err, tc.wantStarted)
			}
			var status, gotPlan string
			if err := pool.QueryRow(ctx,
				`SELECT status, COALESCE(plan, '') FROM billing_account WHERE owner_user_id = $1`, owner,
			).Scan(&status, &gotPlan); err != nil {
				t.Fatal(err)
			}
			if status != tc.wantStatus || gotPlan != tc.plan {
				t.Fatalf("status=%q plan=%q, want status=%q plan=%q", status, gotPlan, tc.wantStatus, tc.plan)
			}
			var audits int
			if err := pool.QueryRow(ctx,
				`SELECT count(*) FROM audit WHERE owner_user_id = $1 AND action = 'billing_status' AND detail = 'trial_pending->trialing'`,
				owner,
			).Scan(&audits); err != nil {
				t.Fatal(err)
			}
			wantAudits := 0
			if tc.wantStarted {
				wantAudits = 1
			}
			if audits != wantAudits {
				t.Fatalf("audit rows = %d, want %d", audits, wantAudits)
			}
		})
	}
}
