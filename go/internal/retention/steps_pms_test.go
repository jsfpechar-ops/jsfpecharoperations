package retention

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPMSCutoffs(t *testing.T) {
	c30, c180 := PMSCutoffs(time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC))
	if c30 != "2026-11-08T00:00:00+00:00" {
		t.Errorf("cutoff30 = %s", c30)
	}
	if c180 != "2026-06-11T00:00:00+00:00" {
		t.Errorf("cutoff180 = %s", c180)
	}
}

// TestPurgePMSDataDryRunThenApply needs the disposable test database. Dry run
// reports what apply then deletes, and a second dry run finds nothing.
func TestPurgePMSDataDryRunThenApply(t *testing.T) {
	dsn := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	today := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	dry, err := PurgePMSData(ctx, pool, today, true, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	applied, err := PurgePMSData(ctx, pool, today, false, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if dry != applied {
		t.Errorf("dry run %+v, apply %+v", dry, applied)
	}
	again, err := PurgePMSData(ctx, pool, today, true, nil)
	if err != nil {
		t.Fatalf("second dry run: %v", err)
	}
	if again != (PMSRetentionSummary{}) {
		t.Errorf("rows left after apply: %+v", again)
	}
}
