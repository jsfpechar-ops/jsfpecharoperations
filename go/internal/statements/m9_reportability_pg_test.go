package statements

import (
	"context"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// TestM9StatementExcludesNotRequiredAndCountsSentAndAcceptedPG covers matrix R01:
//   - Guests with submit_state='not_required' (exempt/Czech citizens) are excluded
//     from UbyPortReportable.
//   - Guests with submit_state IN ('sent', 'accepted') count as UbyPortReported.
func TestM9StatementExcludesNotRequiredAndCountsSentAndAcceptedPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	nowStr := "2026-12-09T12:00:00Z"

	var ownerID, aptID, resID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m9-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt M9', 1, 'm9-a', $2) RETURNING id`, ownerID, nowStr).Scan(&aptID)
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:m9', '2026-12-10', '2026-12-15', 'BDC', 'active', $2, $2) RETURNING id`, aptID, nowStr).Scan(&resID)

	for _, st := range []string{"sent", "accepted", "not_required", "pending"} {
		if _, err := pool.Exec(ctx, `INSERT INTO guest (reservation_id, submit_state, created_at, updated_at)
			VALUES ($1, $2, $3, $3)`, resID, st, nowStr); err != nil {
			t.Fatal(err)
		}
	}

	var stmt MonthlyStatement
	if err := loadUbyPort(ctx, pool, ownerID, "2026-12-01", "2027-01-01", nil, &stmt); err != nil {
		t.Fatal(err)
	}
	// Reportable = sent + accepted + pending = 3 (not_required excluded).
	// Reported = sent + accepted = 2.
	if stmt.UbyPortReportable != 3 || stmt.UbyPortReported != 2 {
		t.Fatalf("UbyPort reportable/reported = %d/%d, want 3/2", stmt.UbyPortReportable, stmt.UbyPortReported)
	}
}
