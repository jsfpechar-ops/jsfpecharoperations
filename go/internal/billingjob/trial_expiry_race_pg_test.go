package billingjob

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
)

// raceInvoicer counts the invoices a paid activation issues. Expiry never issues one.
type raceInvoicer struct {
	mu     sync.Mutex
	issued int
}

func (f *raceInvoicer) IssueForPeriod(context.Context, int64, string, string, time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issued++
	return int64(f.issued), nil
}

func (f *raceInvoicer) IssueSupplementary(context.Context, int64, int64, string, string, string, time.Time) (int64, error) {
	return 0, errors.New("unused")
}

func (f *raceInvoicer) Storno(context.Context, int64, string, time.Time) (int64, error) {
	return 0, errors.New("unused")
}

func (f *raceInvoicer) Send(context.Context, int64) error { return nil }

func (f *raceInvoicer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issued
}

// seedExpiringStandardTrial is a trialing Standard account whose trial ended
// five days before day, so the expiry job will act on it.
func seedExpiringStandardTrial(t *testing.T, pool *pgxpool.Pool, name string, day time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at, email_verified_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z', '2026-12-01T10:00:00Z') RETURNING id`,
		name+"@example.test",
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ends := day.AddDate(0, 0, -5).Format("2006-01-02")
	if _, err := pool.Exec(ctx,
		`INSERT INTO billing_account (owner_user_id, plan, billing_interval, status, trial_started_at, trial_ends_at, updated_at)
		 VALUES ($1, 'standard', 'month', 'trialing', '2026-11-01T00:00:00Z', $2, '2026-12-09T09:00:00Z')`, id, ends); err != nil {
		t.Fatal(err)
	}
	return id
}

type billingRow struct {
	status, plan, interval, periodStart, periodEnd string
}

func loadBillingRow(t *testing.T, pool *pgxpool.Pool, owner int64) billingRow {
	t.Helper()
	var row billingRow
	if err := pool.QueryRow(context.Background(),
		`SELECT status, COALESCE(plan, ''), COALESCE(billing_interval, ''), COALESCE(period_start, ''), COALESCE(period_end, '')
		 FROM billing_account WHERE owner_user_id = $1`, owner,
	).Scan(&row.status, &row.plan, &row.interval, &row.periodStart, &row.periodEnd); err != nil {
		t.Fatal(err)
	}
	return row
}

// TestTrialExpiryDoesNotOverwritePaidUltraPG places a paid Ultra order inside
// the window between the expiry list read and the locked expiry, the barrier
// the race needs. The expiry must recheck under the billing lock and leave the
// new period and its single invoice alone.
func TestTrialExpiryDoesNotOverwritePaidUltraPG(t *testing.T) {
	pool := dbPool(t)
	t.Setenv("UBYHOST_BILLING_ENABLED", "1")
	ctx := context.Background()
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	owner := seedExpiringStandardTrial(t, pool, "barrier", day)
	inv := &raceInvoicer{}

	var placed billing.PlaceResult
	var placeErr error
	hooked := false
	r := &Runner{Pool: pool}
	r.afterExpiryListRead = func(o int64) {
		if o != owner || hooked {
			return
		}
		hooked = true
		placed, placeErr = billing.Place(ctx, pool, inv, owner, billing.OrderValues{Plan: "ultra", BillingInterval: "year"}, day, "host")
	}
	counts, err := r.runTrial(ctx, day)
	if err != nil {
		t.Fatalf("runTrial: %v", err)
	}
	if !hooked || placeErr != nil || placed.Starts != "now" {
		t.Fatalf("paid Ultra placement inside the barrier: hooked=%v err=%v result=%+v", hooked, placeErr, placed)
	}
	if counts.active != 0 || counts.paused != 0 {
		t.Errorf("expiry acted on a paid account: %+v", counts)
	}
	row := loadBillingRow(t, pool, owner)
	wantEnd := billing.PeriodEnd(day, "year").Format("2006-01-02")
	if row.status != "active" || row.plan != "ultra" || row.interval != "year" ||
		row.periodStart != "2026-12-10" || row.periodEnd != wantEnd {
		t.Fatalf("billing row = %+v, want active ultra year 2026-12-10..%s", row, wantEnd)
	}
	if n := inv.count(); n != 1 {
		t.Fatalf("invoices issued = %d, want exactly 1", n)
	}
}

// TestTrialExpiryAndPaidUltraRacePG starts both paths together and checks that
// either the paid Ultra order won, or the expiry won and the order was refused.
// Both outcomes must be one consistent period, with an invoice only for the win.
func TestTrialExpiryAndPaidUltraRacePG(t *testing.T) {
	pool := dbPool(t)
	t.Setenv("UBYHOST_BILLING_ENABLED", "1")
	ctx := context.Background()
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	r := &Runner{Pool: pool}

	const rounds = 25
	outcomes := map[string]int{}
	for i := 0; i < rounds; i++ {
		owner := seedExpiringStandardTrial(t, pool, fmt.Sprintf("race-%d", i), day)
		inv := &raceInvoicer{}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var placeErr, expiryErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, placeErr = billing.Place(ctx, pool, inv, owner, billing.OrderValues{Plan: "ultra", BillingInterval: "year"}, day, "host")
		}()
		go func() {
			defer wg.Done()
			<-start
			_, expiryErr = r.runTrial(ctx, day)
		}()
		close(start)
		wg.Wait()
		if expiryErr != nil {
			t.Fatalf("round %d: runTrial: %v", i, expiryErr)
		}
		row := loadBillingRow(t, pool, owner)
		switch {
		case placeErr == nil:
			outcomes["ultra won"]++
			wantEnd := billing.PeriodEnd(day, "year").Format("2006-01-02")
			if row.status != "active" || row.plan != "ultra" || row.periodStart != "2026-12-10" || row.periodEnd != wantEnd {
				t.Fatalf("round %d: ultra won but row = %+v", i, row)
			}
			if n := inv.count(); n != 1 {
				t.Fatalf("round %d: ultra won with %d invoices", i, n)
			}
		case errors.Is(placeErr, billing.ErrAlreadyOrdered):
			outcomes["expiry won"]++
			wantStart := day.AddDate(0, 0, -4)
			wantEnd := billing.PeriodEnd(wantStart, "month").Format("2006-01-02")
			if row.status != "active" || row.plan != "standard" || row.periodStart != wantStart.Format("2006-01-02") || row.periodEnd != wantEnd {
				t.Fatalf("round %d: expiry won but row = %+v", i, row)
			}
			if n := inv.count(); n != 0 {
				t.Fatalf("round %d: refused order still issued %d invoices", i, n)
			}
		default:
			t.Fatalf("round %d: unexpected placement error %v", i, placeErr)
		}
	}
	t.Logf("race outcomes over %d rounds: %v", rounds, outcomes)
}
