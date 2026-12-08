package hostweb

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	ultraNeedsReplySQL = `SELECT id, guest_display_name, channel_name
FROM inbox_thread
WHERE owner_user_id = $1 AND needs_host AND NOT is_closed
ORDER BY last_message_at DESC`

	ultraPMSExceptionSQL = `SELECT id, code, severity, summary_cs, summary_en, COALESCE(deadline_at, ''), reservation_id
FROM agent_exception
WHERE owner_user_id = $1 AND code LIKE 'pms\_%' AND state = 'open'
ORDER BY created_at`

	ultraChannelErrorSQL = `SELECT count(*) FROM pms_property_map WHERE owner_user_id = $1 AND status = 'error'`
)

// PGUltraTodayStore reads the Ultra command center rows. Each query is scoped
// by owner_user_id = $1.
type PGUltraTodayStore struct {
	Pool *pgxpool.Pool
}

var _ UltraTodayStore = PGUltraTodayStore{}

func (s PGUltraTodayStore) NeedsReplyItems(ctx context.Context, ownerID int64, lang string) ([]UltraActionItem, error) {
	rows, err := s.Pool.Query(ctx, ultraNeedsReplySQL, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UltraActionItem
	for rows.Next() {
		var id int64
		var guest, channel string
		if err := rows.Scan(&id, &guest, &channel); err != nil {
			return nil, err
		}
		title := guest
		if title == "" {
			title = channel
		}
		out = append(out, UltraActionItem{
			Kind:        "needs_host",
			Severity:    ultraSeverityWarning,
			Title:       title,
			Subtitle:    channel,
			ActionLabel: ultraLabel(lang, ultraActionReviewKey),
			ActionHref:  fmt.Sprintf("/inbox/%d", id),
		})
	}
	return out, rows.Err()
}

func (s PGUltraTodayStore) OpenPMSExceptions(ctx context.Context, ownerID int64, lang string) ([]UltraActionItem, error) {
	rows, err := s.Pool.Query(ctx, ultraPMSExceptionSQL, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UltraActionItem
	for rows.Next() {
		var id int64
		var code, severity, summaryCS, summaryEN, deadline string
		var reservationID *int64
		if err := rows.Scan(&id, &code, &severity, &summaryCS, &summaryEN, &deadline, &reservationID); err != nil {
			return nil, err
		}
		title := summaryEN
		if lang == "cs" {
			title = summaryCS
		}
		if title == "" {
			title = code
		}
		labelKey, href := ultraExceptionAction(code, reservationID)
		out = append(out, UltraActionItem{
			Kind:        code,
			Severity:    severity,
			Title:       title,
			Subtitle:    deadline,
			ActionLabel: ultraLabel(lang, labelKey),
			ActionHref:  href,
		})
	}
	return out, rows.Err()
}

func (s PGUltraTodayStore) ChannelErrorCount(ctx context.Context, ownerID int64) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, ultraChannelErrorSQL, ownerID).Scan(&n)
	return n, err
}

func ultraExceptionAction(code string, reservationID *int64) (string, string) {
	stayHref := "/"
	if reservationID != nil {
		stayHref = fmt.Sprintf("/reservations/%d?return_to=/", *reservationID)
	}
	switch code {
	case "pms_ari_failed", "pms_low_review":
		return ultraActionChannelKey, "/apartments"
	case "pms_contact_masked":
		return ultraActionGuestKey, stayHref
	}
	return ultraActionStayKey, stayHref
}
