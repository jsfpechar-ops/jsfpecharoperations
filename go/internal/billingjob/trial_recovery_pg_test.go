package billingjob

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestRecoverStrandedUltraOrdersPG(t *testing.T) {
	t.Setenv("UBYHOST_OPERATOR_NAME", "Operator s.r.o.")
	t.Setenv("UBYHOST_BILLING_IBAN", "CZ6508000000192000145399")
	t.Setenv("UBYHOST_BILLING_BANK_ACCOUNT", "19-2000145399/0800")
	pool := dbPool(t)
	ctx := context.Background()
	r := &Runner{Pool: pool}
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	seed := func(i int, interval, periodStart, periodEnd any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
			fmt.Sprintf("stranded-ultra-%d@example.test", i),
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO billing_account (
			     owner_user_id, plan, status, billing_interval, apartments_billed,
			     period_start, period_end,
			     buyer_name, buyer_street, buyer_city, buyer_zip, buyer_email, updated_at
			 ) VALUES ($1, 'ultra', 'trial_pending', $2, 1, $3, $4,
			     'Stranded Host s.r.o.', 'Dlouha 1', 'Praha', '11000', 'billing@example.test', '2026-12-09T09:00:00Z')`,
			id, interval, periodStart, periodEnd); err != nil {
			t.Fatal(err)
		}
		return id
	}
	countInvoices := func(owner int64, from, to string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM platform_invoice WHERE owner_user_id = $1 AND kind = 'invoice' AND voided = 0
			 AND ($2 = '' OR (period_from = $2 AND period_to = $3))`, owner, from, to,
		).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	status := func(owner int64) (string, string) {
		t.Helper()
		var st, start string
		if err := pool.QueryRow(ctx,
			`SELECT status, COALESCE(period_start::text, '') FROM billing_account WHERE owner_user_id = $1`, owner,
		).Scan(&st, &start); err != nil {
			t.Fatal(err)
		}
		return st, start
	}

	t.Run("activates once and invoices the new period", func(t *testing.T) {
		owner := seed(1, "month", nil, nil)
		for pass := 0; pass < 2; pass++ {
			if err := r.recoverStrandedUltraOrders(ctx, day); err != nil {
				t.Fatal(err)
			}
		}
		if st, start := status(owner); st != "active" || start != "2026-12-10" {
			t.Fatalf("status %q start %q, want active 2026-12-10", st, start)
		}
		if n := countInvoices(owner, "", ""); n != 1 {
			t.Fatalf("invoices = %d, want 1", n)
		}
	})

	t.Run("keeps a stored period and does not invoice it twice", func(t *testing.T) {
		owner := seed(2, "month", "2026-12-01", "2026-12-31")
		if err := r.recoverStrandedUltraOrders(ctx, day); err != nil {
			t.Fatal(err)
		}
		if st, _ := status(owner); st != "active" {
			t.Fatalf("status %q, want active", st)
		}
		if n := countInvoices(owner, "2026-12-01", "2026-12-31"); n != 1 {
			t.Fatalf("invoices for stored period = %d, want 1", n)
		}
	})

	t.Run("skips an order without a billing interval", func(t *testing.T) {
		owner := seed(3, nil, nil, nil)
		if err := r.recoverStrandedUltraOrders(ctx, day); err != nil {
			t.Fatal(err)
		}
		if st, _ := status(owner); st != "trial_pending" {
			t.Fatalf("status %q, want trial_pending", st)
		}
		if n := countInvoices(owner, "", ""); n != 0 {
			t.Fatalf("invoices = %d, want 0", n)
		}
	})
}
