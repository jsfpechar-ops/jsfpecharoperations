package hostweb

import (
	"context"
	"time"
)

// ultraReceiptSQL counts the last 24 hours. Timestamps are RFC3339 UTC text, so
// string comparison against the cutoff is ordered. Leon counts only the replies
// the autopilot sent on its own (send_actor recorded at dispatch), never a
// host-approved send and never a row classified under the policy in force today.
// door_code counts only live scheduled/issued codes, excluding failed, expired, and revoked rows.
const ultraReceiptSQL = `SELECT
  (SELECT count(*) FROM inbox_message m
    WHERE m.owner_user_id = $1 AND m.sender = 'leon' AND m.state = 'sent'
      AND m.send_actor = 'leon_auto' AND m.sent_at >= $2),
  (SELECT count(*) FROM stay_event e
    WHERE e.owner_user_id = $1 AND e.stage = 'accepted' AND e.occurred_at >= $2),
  (SELECT count(*) FROM door_code d
    JOIN apartment a ON a.id = d.apartment_id
    WHERE a.owner_user_id = $1 AND d.revoked_at IS NULL
      AND d.state IN ('pending', 'issuing', 'issued', 'active')
      AND COALESCE(NULLIF(d.issued_at, ''), d.created_at) >= $2)`

var _ Receipt24hStore = PGUltraTodayStore{}

// CountReceipt24h reads the owner's autopilot receipt since the cutoff.
func (s PGUltraTodayStore) CountReceipt24h(ctx context.Context, ownerID int64, since time.Time) (Receipt24h, error) {
	var rc Receipt24h
	err := s.Pool.QueryRow(ctx, ultraReceiptSQL, ownerID, since.UTC().Format(time.RFC3339)).
		Scan(&rc.LeonReplies, &rc.UbyportAccepted, &rc.PINsScheduled)
	return rc, err
}
