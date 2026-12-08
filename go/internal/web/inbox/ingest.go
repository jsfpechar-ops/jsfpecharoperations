package inbox

import (
	"context"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// UpsertFromProvider persists a provider thread and its messages idempotently,
// marking needs_host=true whenever new guest messages arrive.
func (s PGStore) UpsertFromProvider(ctx context.Context, ownerID int64, aptID *int64, provider string, t pms.MessageThread, msgs []pms.Message, now string) (int64, error) {
	lastAt := now
	needsHost := false
	for _, m := range msgs {
		if m.CreatedAt != "" && m.CreatedAt > lastAt {
			lastAt = m.CreatedAt
		}
		if strings.EqualFold(m.Sender, "guest") {
			needsHost = true
		} else {
			needsHost = false
		}
	}
	isInquiry := strings.TrimSpace(t.BookingID) == ""
	var threadID int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO inbox_thread (
	owner_user_id, apartment_id, reservation_id, provider, external_thread_id,
	channel_name, guest_display_name, is_inquiry, is_closed, needs_host,
	last_message_at, created_at, updated_at
) VALUES ($1, $2, NULL, $3, $4, $5, '', $6, false, $7, $8, $9, $9)
ON CONFLICT (owner_user_id, provider, external_thread_id) DO UPDATE SET
	apartment_id = COALESCE(inbox_thread.apartment_id, excluded.apartment_id),
	channel_name = CASE WHEN excluded.channel_name <> '' THEN excluded.channel_name ELSE inbox_thread.channel_name END,
	needs_host = excluded.needs_host,
	last_message_at = GREATEST(inbox_thread.last_message_at, excluded.last_message_at),
	updated_at = excluded.updated_at
RETURNING id`,
		ownerID, aptID, provider, t.ID, t.OTAName, isInquiry, needsHost, lastAt, now,
	).Scan(&threadID)
	if err != nil {
		return 0, err
	}
	for _, m := range msgs {
		sender := "host"
		if strings.EqualFold(m.Sender, "guest") {
			sender = "guest"
		}
		created := m.CreatedAt
		if created == "" {
			created = now
		}
		_, err := s.Pool.Exec(ctx, `INSERT INTO inbox_message (
	thread_id, owner_user_id, external_message_id, sender, body, state,
	leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at
) SELECT $1, $2, $3, $4, $5, 'sent', '', '[]', false, '', '', $6, $6
WHERE NOT EXISTS (
	SELECT 1 FROM inbox_message
	WHERE owner_user_id = $2 AND thread_id = $1 AND external_message_id <> '' AND external_message_id = $3
)`,
			threadID, ownerID, m.ID, sender, m.Body, created,
		)
		if err != nil {
			return threadID, err
		}
	}
	return threadID, nil
}

// LinkByExternalBooking associates an inquiry thread with its reservation once
// Channex emits message_thread_booking_assigned.
func (s PGStore) LinkByExternalBooking(ctx context.Context, ownerID int64, provider, externalThreadID, externalBookingID, now string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE inbox_thread t
SET reservation_id = src.reservation_id, is_inquiry = false, updated_at = $5
FROM reservation_external_source src
WHERE t.owner_user_id = $1 AND t.provider = $2 AND t.external_thread_id = $3
  AND t.reservation_id IS NULL
  AND src.owner_user_id = $1 AND src.provider = $2 AND src.external_booking_id = $4`,
		ownerID, provider, externalThreadID, externalBookingID, now,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
