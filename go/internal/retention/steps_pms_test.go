package retention

import (
	"context"
	"testing"
	"time"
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

// TestPurgePMSDataDryRunThenApply runs against a fresh migrated Postgres
// database via testPool(t). Dry run reports what apply then deletes, and a
// second dry run finds nothing.
func TestPurgePMSDataDryRunThenApply(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	var ownerID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('pms-ret@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_revision_log (revision_id, owner_user_id, provider, external_booking_id, status, received_at, acked_at)
		 VALUES ('rev-old', $1, 'channex', 'bk-1', 'new', '2026-10-01T00:00:00+00:00', '2026-10-01T00:01:00+00:00'),
		        ('rev-new', $1, 'channex', 'bk-2', 'new', '2026-12-07T00:00:00+00:00', '2026-12-07T00:01:00+00:00')`,
		ownerID,
	); err != nil {
		t.Fatal(err)
	}
	today := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	dry, err := PurgePMSData(ctx, pool, today, true, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.RevisionLogs != 1 {
		t.Fatalf("dry run RevisionLogs = %d, want 1", dry.RevisionLogs)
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
