package billing

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countingInvoiceStub struct{ issued, sent atomic.Int32 }

func (s *countingInvoiceStub) IssueForPeriod(_ context.Context, _ int64, _, _ string, _ time.Time) (int64, error) {
	s.issued.Add(1)
	return 7, nil
}

func (s *countingInvoiceStub) IssueSupplementary(_ context.Context, _ int64, _ int64, _, _, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

func (s *countingInvoiceStub) Send(_ context.Context, _ int64) error {
	s.sent.Add(1)
	return nil
}

func (s *countingInvoiceStub) Storno(_ context.Context, _ int64, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

type placeInvoiceStub struct{ issued, sent int }

func (s *placeInvoiceStub) IssueForPeriod(_ context.Context, _ int64, _, _ string, _ time.Time) (int64, error) {
	s.issued++
	return 7, nil
}

func (s *placeInvoiceStub) IssueSupplementary(_ context.Context, _ int64, _ int64, _, _, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

func (s *placeInvoiceStub) Send(_ context.Context, _ int64) error {
	s.sent++
	return nil
}

func (s *placeInvoiceStub) Storno(_ context.Context, _ int64, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

func TestPlaceUltraOnTrialPendingActivatesImmediatelyPG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	seed := func(name string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
			name+"@example.test",
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO billing_account (owner_user_id, status, updated_at)
			 VALUES ($1, 'trial_pending', '2026-12-09T09:00:00Z')`, id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	ultraOwner := seed("ultra-order")
	ultraInv := &placeInvoiceStub{}
	res, err := Place(ctx, pool, ultraInv, ultraOwner, OrderValues{Plan: "ultra", BillingInterval: "month"}, today, "host")
	if err != nil {
		t.Fatal(err)
	}
	if res.Starts != "now" || res.Date != isoDay(dayOf(today)) || res.InvoiceID != 7 {
		t.Fatalf("ultra place result = %+v", res)
	}
	var status, plan, periodStart, periodEnd string
	if err := pool.QueryRow(ctx,
		`SELECT status, COALESCE(plan, ''), COALESCE(period_start, ''), COALESCE(period_end, '')
		 FROM billing_account WHERE owner_user_id = $1`, ultraOwner,
	).Scan(&status, &plan, &periodStart, &periodEnd); err != nil {
		t.Fatal(err)
	}
	if status != "active" || plan != "ultra" || periodStart == "" || periodEnd == "" {
		t.Fatalf("ultra account status=%q plan=%q period=%q..%q", status, plan, periodStart, periodEnd)
	}
	if ultraInv.issued != 1 || ultraInv.sent != 1 {
		t.Fatalf("ultra invoices issued=%d sent=%d, want 1 and 1", ultraInv.issued, ultraInv.sent)
	}

	maxOwner := seed("max-order")
	maxInv := &placeInvoiceStub{}
	res, err = Place(ctx, pool, maxInv, maxOwner, OrderValues{Plan: "max", BillingInterval: "month"}, today, "host")
	if err != nil {
		t.Fatal(err)
	}
	if res.Starts != "trial_end" || res.Date != "" {
		t.Fatalf("max place result = %+v, want trial_end with empty date", res)
	}
	if maxInv.issued != 0 || maxInv.sent != 0 {
		t.Fatalf("max trial_pending issued %d invoices, want none", maxInv.issued)
	}
	if err := pool.QueryRow(ctx,
		`SELECT status FROM billing_account WHERE owner_user_id = $1`, maxOwner,
	).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "trial_pending" {
		t.Fatalf("max status = %q, want trial_pending", status)
	}
}

func TestPlaceUltraOnTrialingActivatesImmediatelyPG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	var owner int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
		 VALUES ('trialing-ultra@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
	).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO billing_account (owner_user_id, status, plan, billing_interval, trial_started_at, trial_ends_at, updated_at)
		 VALUES ($1, 'trialing', 'standard', 'month', '2026-12-01', '2026-12-31', '2026-12-09T09:00:00Z')`, owner); err != nil {
		t.Fatal(err)
	}

	inv := &countingInvoiceStub{}
	res, err := Place(ctx, pool, inv, owner, OrderValues{Plan: "ultra", BillingInterval: "month"}, today, "host")
	if err != nil {
		t.Fatal(err)
	}
	if res.Starts != "now" || res.Date != isoDay(dayOf(today)) || res.InvoiceID != 7 {
		t.Fatalf("trialing ultra place result = %+v", res)
	}
	var status, plan, trialStart, trialEnd, periodStart string
	if err := pool.QueryRow(ctx,
		`SELECT status, COALESCE(plan, ''), COALESCE(trial_started_at, ''), COALESCE(trial_ends_at, ''), COALESCE(period_start, '')
		 FROM billing_account WHERE owner_user_id = $1`, owner,
	).Scan(&status, &plan, &trialStart, &trialEnd, &periodStart); err != nil {
		t.Fatal(err)
	}
	if status != "active" || plan != "ultra" || trialStart != "" || trialEnd != "" || periodStart == "" {
		t.Fatalf("trialing ultra account status=%q plan=%q trial=%q..%q period_start=%q", status, plan, trialStart, trialEnd, periodStart)
	}
	if inv.issued.Load() != 1 || inv.sent.Load() != 1 {
		t.Fatalf("issued=%d sent=%d, want 1 and 1", inv.issued.Load(), inv.sent.Load())
	}
}

func TestPlaceConcurrentUltraOrdersIssueOneInvoicePG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	var owner int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
		 VALUES ('concurrent-ultra@example.test', 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
	).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO billing_account (owner_user_id, status, updated_at)
		 VALUES ($1, 'trial_pending', '2026-12-09T09:00:00Z')`, owner); err != nil {
		t.Fatal(err)
	}

	inv := &countingInvoiceStub{}
	const callers = 2
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = Place(ctx, pool, inv, owner, OrderValues{Plan: "ultra", BillingInterval: "month"}, today, "host")
		}()
	}
	wg.Wait()

	var placed, alreadyOrdered int
	for _, err := range errs {
		switch {
		case err == nil:
			placed++
		case errors.Is(err, ErrAlreadyOrdered):
			alreadyOrdered++
		default:
			t.Fatalf("unexpected Place error: %v", err)
		}
	}
	if placed != 1 || alreadyOrdered != callers-1 {
		t.Fatalf("placed=%d already_ordered=%d, want 1 and %d", placed, alreadyOrdered, callers-1)
	}
	if inv.issued.Load() != 1 || inv.sent.Load() != 1 {
		t.Fatalf("issued=%d sent=%d, want 1 and 1", inv.issued.Load(), inv.sent.Load())
	}
}
