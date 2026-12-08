package inbox

import (
	"context"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// UpsertFromProvider persists a provider thread and its messages idempotently,
// determining needs_host from the chronologically latest message regardless of
// API iteration order (newest-first vs oldest-first), and linking reservation_id
// immediately when the thread already carries a booking relationship.
func (s PGStore) UpsertFromProvider(ctx context.Context, ownerID int64, aptID *int64, provider string, t pms.MessageThread, msgs []pms.Message, now string) (int64, error) {
	latestAt := t.LastMessageReceivedAt
	latestSender := ""
	for _, m := range msgs {
		ts := m.CreatedAt
		if ts == "" {
			ts = now
		}
		if latestSender == "" || ts >= latestAt {
			latestAt = ts
			latestSender = m.Sender
		}
	}
	if latestAt == "" {
		latestAt = now
	}
	needsHost := strings.EqualFold(latestSender, "guest")
	isInquiry := strings.TrimSpace(t.BookingID) == ""

	var resID *int64
	if !isInquiry {
		var foundID int64
		if err := s.Pool.QueryRow(ctx,
			`SELECT reservation_id FROM reservation_external_source
			 WHERE owner_user_id = $1 AND provider = $2 AND external_booking_id = $3`,
			ownerID, provider, t.BookingID,
		).Scan(&foundID); err == nil && foundID > 0 {
			resID = &foundID
		}
	}

	var threadID int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO inbox_thread (
	owner_user_id, apartment_id, reservation_id, provider, external_thread_id,
	channel_name, guest_display_name, is_inquiry, is_closed, needs_host,
	last_message_at, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12)
ON CONFLICT (owner_user_id, provider, external_thread_id) DO UPDATE SET
	apartment_id = COALESCE(inbox_thread.apartment_id, excluded.apartment_id),
	reservation_id = COALESCE(inbox_thread.reservation_id, excluded.reservation_id),
	channel_name = CASE WHEN excluded.channel_name <> '' THEN excluded.channel_name ELSE inbox_thread.channel_name END,
	guest_display_name = CASE WHEN excluded.guest_display_name <> '' THEN excluded.guest_display_name ELSE inbox_thread.guest_display_name END,
	is_inquiry = CASE WHEN COALESCE(inbox_thread.reservation_id, excluded.reservation_id) IS NOT NULL THEN false ELSE excluded.is_inquiry END,
	is_closed = excluded.is_closed,
	needs_host = CASE WHEN excluded.last_message_at >= inbox_thread.last_message_at THEN excluded.needs_host ELSE inbox_thread.needs_host END,
	last_message_at = GREATEST(inbox_thread.last_message_at, excluded.last_message_at),
	updated_at = excluded.updated_at
RETURNING id`,
		ownerID, aptID, resID, provider, t.ID, t.OTAName, t.Title, isInquiry, t.IsClosed, needsHost, latestAt, now,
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
		// If this provider host message matches an unresolved local outbound send,
		// reconcile that row to sent with external_message_id before inserting.
		if sender == "host" && m.ID != "" {
			tag, uerr := s.Pool.Exec(ctx, `UPDATE inbox_message SET state = 'sent', external_message_id = $4, sent_at = $5
				WHERE id = (
					SELECT id FROM inbox_message
					WHERE owner_user_id = $1 AND thread_id = $2
					  AND state IN ('sending', 'unknown_outcome') AND body = $3
					ORDER BY id DESC LIMIT 1
				)`, ownerID, threadID, m.Body, m.ID, created)
			if uerr == nil && tag.RowsAffected() == 1 {
				continue
			}
		}
		_, err := s.Pool.Exec(ctx, `INSERT INTO inbox_message (
	thread_id, owner_user_id, external_message_id, sender, body, state,
	leon_kind, leon_sources_json, leon_upset, leon_host_summary, last_error, created_at, sent_at
) VALUES ($1, $2, $3, $4, $5, 'sent', '', '[]', false, '', '', $6, $6)
ON CONFLICT (owner_user_id, thread_id, external_message_id) WHERE external_message_id <> '' DO NOTHING`,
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
