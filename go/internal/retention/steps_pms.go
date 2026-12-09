package retention

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PMS retention windows from brief 2140. The helper is standalone: the nightly
// steps list stays as it is, so TestStepsOrderMatchesPython keeps its order.
const (
	pmsLogDays       = 30
	pmsInquiryDays   = 180
	pmsAutopriceDays = 90
)

func autopriceSnapshotCutoff(today time.Time) time.Time {
	d := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	return d.AddDate(0, 0, -pmsAutopriceDays)
}

// PMSRetentionSummary counts the rows a PMS purge removes, or would remove in a dry run.
type PMSRetentionSummary struct {
	RevisionLogs       int
	ARIOutbox          int
	ClosedInquiries    int
	WebhookInbox       int
	ResolvedUnmapped   int
	AutopriceSnapshots int
	HostActionTokens   int
}

// PMSCutoffs returns the text cutoffs (pyISO format, as the columns store them)
// for revision and ARI rows (30 days) and for closed inquiries (180 days).
func PMSCutoffs(today time.Time) (cutoff30, cutoff180 string) {
	d := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	return pyISO(d.AddDate(0, 0, -pmsLogDays)), pyISO(d.AddDate(0, 0, -pmsInquiryDays))
}

// PurgePMSData deletes in one transaction and rolls back on a dry run. owner nil
// means every owner. Inquiry messages go with their thread (ON DELETE CASCADE).
func PurgePMSData(ctx context.Context, pool *pgxpool.Pool, today time.Time, dryRun bool, owner *int64) (PMSRetentionSummary, error) {
	var sum PMSRetentionSummary
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.pms_revision_log')::text`).Scan(&reg); err != nil {
		return sum, err
	}
	if reg == nil {
		return sum, nil
	}
	cut30, cut180 := PMSCutoffs(today)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return sum, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if sum.RevisionLogs, err = pmsPurge(ctx, tx, dryRun, "pms_revision_log",
		`received_at < $2`, owner, cut30); err != nil {
		return sum, err
	}
	if sum.ARIOutbox, err = pmsPurge(ctx, tx, dryRun, "pms_ari_outbox",
		`state IN ('synced', 'failed') AND created_at < $2`, owner, cut30); err != nil {
		return sum, err
	}
	if sum.ClosedInquiries, err = pmsPurge(ctx, tx, dryRun, "inbox_thread",
		`is_inquiry AND is_closed AND reservation_id IS NULL AND last_message_at < $2`, owner, cut180); err != nil {
		return sum, err
	}
	if owner == nil {
		var whReg *string
		if err := tx.QueryRow(ctx, `SELECT to_regclass('public.pms_webhook_inbox')::text`).Scan(&whReg); err == nil && whReg != nil {
			if sum.WebhookInbox, err = pmsPurgeGlobal(ctx, tx, dryRun, "pms_webhook_inbox",
				`state IN ('done', 'failed') AND received_at < $1`, cut30); err != nil {
				return sum, err
			}
		}
		var unReg *string
		if err := tx.QueryRow(ctx, `SELECT to_regclass('public.pms_unmapped_revision')::text`).Scan(&unReg); err == nil && unReg != nil {
			if sum.ResolvedUnmapped, err = pmsPurgeGlobal(ctx, tx, dryRun, "pms_unmapped_revision",
				`resolved_at IS NOT NULL AND resolved_at < $1`, cut30); err != nil {
				return sum, err
			}
		}
	}
	var apReg *string
	if err := tx.QueryRow(ctx, `SELECT to_regclass('public.pms_autoprice_snapshot')::text`).Scan(&apReg); err != nil {
		return sum, err
	}
	if apReg != nil {
		if sum.AutopriceSnapshots, err = pmsPurgeTenant(ctx, tx, dryRun, "pms_autoprice_snapshot",
			`computed_at < $2`, owner, autopriceSnapshotCutoff(today)); err != nil {
			return sum, err
		}
	}
	var tokReg *string
	if err := tx.QueryRow(ctx, `SELECT to_regclass('public.host_action_token')::text`).Scan(&tokReg); err != nil {
		return sum, err
	}
	if tokReg != nil {
		if sum.HostActionTokens, err = pmsPurgeTenant(ctx, tx, dryRun, "host_action_token",
			`(expires_at < $2 OR (used_at IS NOT NULL AND used_at < $2))`, owner, today.Add(-24*time.Hour)); err != nil {
			return sum, err
		}
	}
	if dryRun {
		return sum, nil
	}
	return sum, tx.Commit(ctx)
}

func pmsPurgeTenant(ctx context.Context, db pmsExecer, dryRun bool, table, cond string, tenant *int64, cutoff time.Time) (int, error) {
	where := `($1::bigint IS NULL OR tenant_id = $1::bigint) AND ` + cond
	if dryRun {
		var n int
		err := db.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+where, tenant, cutoff).Scan(&n)
		return n, err
	}
	tag, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE `+where, tenant, cutoff)
	return int(tag.RowsAffected()), err
}

func pmsPurgeGlobal(ctx context.Context, db pmsExecer, dryRun bool, table, cond, cutoff string) (int, error) {
	if dryRun {
		var n int
		err := db.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+cond, cutoff).Scan(&n)
		return n, err
	}
	tag, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE `+cond, cutoff)
	return int(tag.RowsAffected()), err
}

type pmsExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func pmsPurge(ctx context.Context, db pmsExecer, dryRun bool, table, cond string, owner *int64, cutoff string) (int, error) {
	where := `($1::bigint IS NULL OR owner_user_id = $1::bigint) AND ` + cond
	if dryRun {
		var n int
		err := db.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+where, owner, cutoff).Scan(&n)
		return n, err
	}
	tag, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE `+where, owner, cutoff)
	return int(tag.RowsAffected()), err
}
