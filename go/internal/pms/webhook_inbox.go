package pms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// WebhookInboxItem is one durably stored webhook event in pms_webhook_inbox.
type WebhookInboxItem struct {
	ID                 int64
	Provider           string
	EventType          string
	ExternalPropertyID string
	ObjectID           string
	PayloadJSON        string
	Attempts           int
}

// EnqueueWebhookEvent persists a verified webhook durably BEFORE returning HTTP 200.
// Duplicates (same provider + deterministic dedupe key) are safely ignored.
func (s *PGStore) EnqueueWebhookEvent(ctx context.Context, provider string, ev WebhookEvent, now time.Time) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	h := sha256.Sum256(append([]byte(ev.Event+"|"+ev.PropertyID+"|"+ev.ObjectID+"|"), payload...))
	dedupe := hex.EncodeToString(h[:16])
	ts := stamp(now)
	_, err = s.Pool.Exec(ctx, `INSERT INTO pms_webhook_inbox (
		provider, event_type, external_property_id, object_id, payload_json,
		dedupe_key, state, attempts, available_at, received_at
	) VALUES ($1, $2, $3, $4, $5, $6, 'pending', 0, $7, $7)
	ON CONFLICT (provider, dedupe_key) DO NOTHING`,
		provider, ev.Event, ev.PropertyID, ev.ObjectID, string(payload), dedupe, ts)
	return err
}

// ClaimPendingWebhooks reclaims expired processing leases and claims up to limit
// due pending webhook rows atomically with a 2-minute lease.
func (s *PGStore) ClaimPendingWebhooks(ctx context.Context, now time.Time, limit int) ([]WebhookInboxItem, error) {
	nowStr := stamp(now)
	lease := stamp(now.Add(2 * time.Minute))
	_, _ = s.Pool.Exec(ctx, `UPDATE pms_webhook_inbox SET state = 'pending', lease_until = ''
		WHERE state = 'processing' AND (lease_until = '' OR lease_until <= $1)`, nowStr)

	rows, err := s.Pool.Query(ctx, `UPDATE pms_webhook_inbox SET state = 'processing', lease_until = $2
		WHERE id IN (
			SELECT id FROM pms_webhook_inbox
			WHERE state = 'pending' AND available_at <= $1
			ORDER BY id LIMIT $3 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, provider, event_type, external_property_id, object_id, payload_json, attempts`,
		nowStr, lease, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[WebhookInboxItem])
}

func (s *PGStore) MarkWebhookDone(ctx context.Context, id int64, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pms_webhook_inbox SET state = 'done', lease_until = '', processed_at = $2, last_error = ''
		WHERE id = $1`, id, stamp(now))
	return err
}

func (s *PGStore) RetryOrFailWebhook(ctx context.Context, id int64, attempts int, errMsg string, now time.Time) error {
	if attempts >= 8 {
		_, err := s.Pool.Exec(ctx, `UPDATE pms_webhook_inbox SET state = 'failed', attempts = $2, lease_until = '',
			last_error = $3, processed_at = $4 WHERE id = $1`, id, attempts, errMsg, stamp(now))
		return err
	}
	delay := time.Duration(attempts) * 30 * time.Second
	if delay > 10*time.Minute {
		delay = 10 * time.Minute
	}
	_, err := s.Pool.Exec(ctx, `UPDATE pms_webhook_inbox SET state = 'pending', attempts = $2, lease_until = '',
		available_at = $3, last_error = $4 WHERE id = $1`, id, attempts, stamp(now.Add(delay)), errMsg)
	return err
}
