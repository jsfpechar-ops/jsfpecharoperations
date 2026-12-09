package obs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// TestM10PreAckBookingWebhookAgeAndJourneyUnknownOutcomePG covers matrix R02 & P02:
//   - A pending booking webhook in pms_webhook_inbox (before any revision_log row)
//     advances OldestUnackedRevisionAgeSeconds so critical alerts fire on stalled processing.
//   - A pms_journey_message in state='unknown_outcome' increments JourneyUnknownOutcome.
func TestM10PreAckBookingWebhookAgeAndJourneyUnknownOutcomePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 10, 0, 0, time.UTC)
	tenMinAgo := now.Add(-10 * time.Minute).Format(time.RFC3339)

	if _, err := pool.Exec(ctx, `INSERT INTO pms_webhook_inbox (provider, event_type, payload_json, dedupe_key, state, available_at, received_at)
		VALUES ('channex', 'booking_new', '{}', 'dk-m10-1', 'pending', $1, $1)`, tenMinAgo); err != nil {
		t.Fatal(err)
	}

	var ownerID, aptID, resID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('m10-owner@ex.test', 'h', 'host', 1, $1) RETURNING id`, tenMinAgo).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt M10', 1, 'm10-a', $2) RETURNING id`, ownerID, tenMinAgo).Scan(&aptID)
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at)
		VALUES ($1, 'channex', 'channex:m10', '2026-12-20', '2026-12-22', 'BDC', 'active', $2, $2) RETURNING id`, aptID, tenMinAgo).Scan(&resID)
	if _, err := pool.Exec(ctx, `INSERT INTO pms_journey_message (owner_user_id, reservation_id, apartment_id, provider, external_booking_id, kind, lang, state, external_message_id, last_error, created_at)
		VALUES ($1, $2, $3, 'channex', 'bk-m10', 'welcome', 'en', 'unknown_outcome', '', 'timeout', $4)`,
		ownerID, resID, aptID, tenMinAgo); err != nil {
		t.Fatal(err)
	}

	snap, err := CollectPMSSnapshot(ctx, pool, now)
	if err != nil {
		t.Fatal(err)
	}
	if snap.OldestUnackedRevisionAgeSeconds < 599 {
		t.Fatalf("OldestUnackedRevisionAgeSeconds = %v, want >= 600 for 10m-old pending booking webhook", snap.OldestUnackedRevisionAgeSeconds)
	}
	if snap.JourneyUnknownOutcome != 1 {
		t.Fatalf("JourneyUnknownOutcome = %d, want 1", snap.JourneyUnknownOutcome)
	}
	var b strings.Builder
	WritePMSMetrics(&b, snap)
	if !strings.Contains(b.String(), "ubyhost_pms_journey_unknown_outcome_total 1") {
		t.Fatalf("missing journey unknown_outcome gauge in metrics:\n%s", b.String())
	}
}
