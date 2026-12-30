package billingjob

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestReconcileLegacyUltraTrialingPG(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	r := &Runner{Pool: pool}

	cases := []struct {
		name      string
		auditPlan string
		wantPlan  string
	}{
		{"max-audit", "max month", "max"},
		{"no-audit", "", "standard"},
		{"ultra-audit-only", "ultra month", "standard"},
	}
	owners := map[string]int64{}
	for _, tc := range cases {
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at, email)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z', $1) RETURNING id`,
			fmt.Sprintf("legacy-ultra-%s@example.test", tc.name),
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO billing_account (owner_user_id, plan, status, billing_interval, trial_started_at, trial_ends_at, updated_at)
			 VALUES ($1, 'ultra', 'trialing', 'month', '2026-12-01', '2026-12-31', '2026-12-09T09:00:00Z')`, id); err != nil {
			t.Fatal(err)
		}
		if tc.auditPlan != "" {
			if _, err := pool.Exec(ctx,
				`INSERT INTO audit (at, actor, action, detail, owner_user_id)
				 VALUES ('2026-11-01T10:00:00+00:00', 'host', 'billing_order', $1, $2)`, tc.auditPlan, id); err != nil {
				t.Fatal(err)
			}
		}
		owners[tc.name] = id
	}

	if err := r.reconcileLegacyUltraTrials(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		var plan, status, trialEnd string
		if err := pool.QueryRow(ctx,
			`SELECT plan, status, COALESCE(trial_ends_at, '') FROM billing_account WHERE owner_user_id = $1`,
			owners[tc.name]).Scan(&plan, &status, &trialEnd); err != nil {
			t.Fatal(err)
		}
		if plan != tc.wantPlan || status != "trialing" || trialEnd != "2026-12-31" {
			t.Fatalf("%s: plan=%q status=%q trial_ends_at=%q, want plan=%q status=trialing trial_ends_at=2026-12-31",
				tc.name, plan, status, trialEnd, tc.wantPlan)
		}
	}
}

func TestRecoverUnsentInvoicesPG(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	t.Setenv("UBYHOST_OPERATOR_NAME", "Operator s.r.o.")
	t.Setenv("UBYHOST_BILLING_IBAN", "CZ6508000000192000145399")
	t.Setenv("UBYHOST_BILLING_BANK_ACCOUNT", "19-2000145399/0800")
	pool := dbPool(t)
	ctx := context.Background()
	r := &Runner{Pool: pool}

	var owner int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at, email)
		 VALUES ('unsent-invoice@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z', 'unsent-invoice@example.test')
		 RETURNING id`,
	).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	stamp := func(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05") + "+00:00" }
	insert := func(seq int, at time.Time, periodFrom, periodTo string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO platform_invoice (owner_user_id, kind, seq_year, seq_no, number, vs, issue_date, due_date,
			   period_from, period_to, total_haler, voided, snapshot_json, created_at)
			 VALUES ($1, 'invoice', 2026, $2, $3, $4, $5, '2026-12-15', $6, $7, 29900, 0, '{}', $8)
			 RETURNING id`,
			owner, seq, fmt.Sprintf("UH-2026-%04d", seq), fmt.Sprintf("2026%04d", seq), at.UTC().Format(isoDate), periodFrom, periodTo, stamp(at),
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	fresh := insert(1, time.Now(), "2026-12-01", "2026-12-31")
	old := insert(2, time.Now().AddDate(0, 0, -30), "2026-11-01", "2026-11-30")
	mailed := insert(3, time.Now(), "2026-10-01", "2026-10-31")
	if err := (&Invoicer{Pool: pool}).Send(ctx, mailed); err != nil {
		t.Fatal(err)
	}

	if err := r.recoverUnsentInvoices(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	count := func(key string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM email_outbox WHERE idempotency_key = $1`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(fmt.Sprintf("billing-invoice-%d", fresh)); n != 1 {
		t.Fatalf("fresh unsent invoice has %d outbox rows, want 1", n)
	}
	if n := count(fmt.Sprintf("billing-invoice-%d", old)); n != 0 {
		t.Fatalf("invoice older than 7 days has %d outbox rows, want 0", n)
	}
	if n := count(fmt.Sprintf("billing-invoice-%d", mailed)); n != 1 {
		t.Fatalf("already mailed invoice has %d outbox rows, want 1", n)
	}
}
