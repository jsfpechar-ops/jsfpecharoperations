package obs

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PMSSnapshot is the PMS state exported to Prometheus. OldestUnackedRevisionAgeSeconds
// is 0 when no revision is waiting for an acknowledgement.
type PMSSnapshot struct {
	ARIOutboxPending                int64
	ARIOutboxFailed                 int64
	WebhookInboxPending             int64
	WebhookInboxFailed              int64
	OldestUnackedRevisionAgeSeconds float64
	UnmappedRevisionsOpen           int64
	InboxUnknownOutcome             int64
}

// CollectPMSSnapshot reads the PMS gauges. It returns a zero snapshot when the PMS
// tables are not migrated yet, so /metrics still works on a fresh database.
func CollectPMSSnapshot(ctx context.Context, pool *pgxpool.Pool, now time.Time) (PMSSnapshot, error) {
	var s PMSSnapshot
	var present bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.pms_ari_outbox') IS NOT NULL`).Scan(&present); err != nil {
		return s, err
	}
	if !present {
		return s, nil
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'pending'), count(*) FILTER (WHERE state = 'failed')
		FROM pms_ari_outbox`).Scan(&s.ARIOutboxPending, &s.ARIOutboxFailed); err != nil {
		return s, err
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'pending'), count(*) FILTER (WHERE state = 'failed')
		FROM pms_webhook_inbox`).Scan(&s.WebhookInboxPending, &s.WebhookInboxFailed); err != nil {
		return s, err
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pms_unmapped_revision
		WHERE resolved_at IS NULL OR resolved_at = ''`).Scan(&s.UnmappedRevisionsOpen); err != nil {
		return s, err
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM inbox_message WHERE state = 'unknown_outcome'`).Scan(&s.InboxUnknownOutcome); err != nil {
		return s, err
	}
	var oldest *string
	if err := pool.QueryRow(ctx, `SELECT min(received_at) FROM pms_revision_log WHERE acked_at IS NULL`).Scan(&oldest); err != nil {
		return s, err
	}
	if oldest != nil {
		t, err := time.Parse(time.RFC3339Nano, *oldest)
		if err != nil {
			return s, err
		}
		if age := now.Sub(t).Seconds(); age > 0 {
			s.OldestUnackedRevisionAgeSeconds = age
		}
	}
	return s, nil
}

// WritePMSMetrics appends the PMS gauges in Prometheus text format.
func WritePMSMetrics(b *strings.Builder, s PMSSnapshot) {
	writePMSGauge(b, "ubyhost_pms_ari_outbox_pending", float64(s.ARIOutboxPending))
	writePMSGauge(b, "ubyhost_pms_ari_outbox_failed", float64(s.ARIOutboxFailed))
	writePMSGauge(b, "ubyhost_pms_webhook_inbox_pending", float64(s.WebhookInboxPending))
	writePMSGauge(b, "ubyhost_pms_webhook_inbox_failed", float64(s.WebhookInboxFailed))
	writePMSGauge(b, "ubyhost_pms_oldest_unacked_revision_age_seconds", s.OldestUnackedRevisionAgeSeconds)
	writePMSGauge(b, "ubyhost_pms_unmapped_revisions_open", float64(s.UnmappedRevisionsOpen))
	writePMSGauge(b, "ubyhost_pms_inbox_unknown_outcome_total", float64(s.InboxUnknownOutcome))
}

func writePMSGauge(b *strings.Builder, name string, v float64) {
	fmt.Fprintf(b, "# TYPE %s gauge\n%s %s\n", name, name, strconv.FormatFloat(v, 'f', -1, 64))
}
