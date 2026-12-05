package exceptions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ListUnified returns the owner's active operational exceptions across both
// existing tables (alert, guest_question, door_code) and agent_exception (when
// migrated), normalized into the fixed 12-code catalogue and sorted by urgency.
func ListUnified(ctx context.Context, pool *pgxpool.Pool, ownerID int64, limit int) ([]Exception, error) {
	if pool == nil {
		return nil, errors.New("exceptions: pool is nil")
	}
	if ownerID <= 0 {
		return nil, errors.New("exceptions: owner_id is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	var out []Exception

	// 1. Persistent agent_exception rows (when migration 00031 is applied).
	if ok, _ := tableExists(ctx, pool, "agent_exception"); ok {
		rows, err := pool.Query(ctx, `
			SELECT e.id, COALESCE(e.apartment_id, 0), COALESCE(a.internal_name, ''),
			       COALESCE(e.reservation_id, 0), e.code, e.severity, e.state,
			       COALESCE(NULLIF(e.summary_en,''), e.summary_cs, ''), COALESCE(e.created_at, ''),
			       COALESCE(e.deadline_at, '')
			FROM agent_exception e
			LEFT JOIN apartment a ON a.id = e.apartment_id
			WHERE e.owner_user_id = $1 AND e.state = 'open'
			ORDER BY e.id DESC LIMIT $2`, ownerID, limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ex Exception
			ex.Source = "agent_exception"
			ex.OwnerUserID = ownerID
			if err := rows.Scan(
				&ex.ID, &ex.ApartmentID, &ex.PropertyName, &ex.ReservationID,
				&ex.Code, &ex.Severity, &ex.State, &ex.Title, &ex.CreatedAt, &ex.DeadlineAt,
			); err != nil {
				rows.Close()
				return nil, err
			}
			if def, ok := LookupCode(ex.Code); ok {
				ex.Fixer = def.Fixer
				ex.OneTapActions = def.OneTapActions
			}
			ex.URL = exceptionURL(ex)
			out = append(out, ex)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	// 2. Open operational alerts from the live alert table.
	aRows, err := pool.Query(ctx, `
		SELECT al.id, COALESCE(al.apartment_id, 0), COALESCE(a.internal_name, ''),
		       COALESCE(al.reservation_id, 0), COALESCE(al.kind, ''), COALESCE(al.level, 'warning'),
		       COALESCE(al.message, ''), COALESCE(al.created_at, '')
		FROM alert al
		LEFT JOIN apartment a ON a.id = al.apartment_id
		WHERE al.owner_user_id = $1
		  AND al.resolved_at IS NULL
		  AND COALESCE(al.user_dismissed, 0) = 0
		ORDER BY al.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	for aRows.Next() {
		var id, aptID, resID int64
		var aptName, kind, level, msg, created string
		if err := aRows.Scan(&id, &aptID, &aptName, &resID, &kind, &level, &msg, &created); err != nil {
			aRows.Close()
			return nil, err
		}
		code := MapAlertKindToCode(kind)
		def, _ := LookupCode(code)
		ex := Exception{
			ID:            id,
			Source:        "alert",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          code,
			Severity:      normalizeSeverity(level, def.DefaultSeverity),
			Fixer:         def.Fixer,
			State:         StateOpen,
			Title:         clipText(msg, 180),
			OneTapActions: def.OneTapActions,
			CreatedAt:     created,
		}
		if ex.Title == "" {
			ex.Title = def.TitleEN
		}
		ex.URL = exceptionURL(ex)
		out = append(out, ex)
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return nil, err
	}

	// 3. Open escalated Leon guest questions (reservation_id lives on guest_chat).
	qRows, err := pool.Query(ctx, `
		SELECT q.id, q.apartment_id, a.internal_name, COALESCE(gc.reservation_id, 0),
		       COALESCE(q.summary, ''), COALESCE(q.created_at, '')
		FROM guest_question q
		JOIN apartment a ON a.id = q.apartment_id
		LEFT JOIN guest_chat gc ON gc.id = q.chat_id
		WHERE a.owner_user_id = $1 AND q.status = 'open'
		ORDER BY q.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defLeon := Catalogue[CodeLeonQuestionEscalated]
	for qRows.Next() {
		var id, aptID, resID int64
		var aptName, summary, created string
		if err := qRows.Scan(&id, &aptID, &aptName, &resID, &summary, &created); err != nil {
			qRows.Close()
			return nil, err
		}
		title := clipText(strings.TrimSpace(summary), 180)
		if title == "" {
			title = defLeon.TitleEN
		}
		out = append(out, Exception{
			ID:            id,
			Source:        "guest_question",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          CodeLeonQuestionEscalated,
			Severity:      defLeon.DefaultSeverity,
			Fixer:         defLeon.Fixer,
			State:         StateOpen,
			Title:         title,
			OneTapActions: defLeon.OneTapActions,
			URL:           fmt.Sprintf("/apartments/%d/leon", aptID),
			CreatedAt:     created,
		})
	}
	qRows.Close()
	if err := qRows.Err(); err != nil {
		return nil, err
	}

	// 4. Failed smart-lock door codes on active stays.
	dcRows, err := pool.Query(ctx, `
		SELECT dc.id, dc.apartment_id, a.internal_name, dc.reservation_id,
		       COALESCE(dc.last_error, ''), COALESCE(dc.updated_at, '')
		FROM door_code dc
		JOIN apartment a ON a.id = dc.apartment_id
		JOIN reservation r ON r.id = dc.reservation_id
		WHERE a.owner_user_id = $1
		  AND r.status = 'active' AND r.archived_at IS NULL
		  AND dc.state IN ('failed', 'revoke_failed')
		ORDER BY dc.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defLock := Catalogue[CodeLockCodeFailed]
	for dcRows.Next() {
		var id, aptID, resID int64
		var aptName, lastErr, updated string
		if err := dcRows.Scan(&id, &aptID, &aptName, &resID, &lastErr, &updated); err != nil {
			dcRows.Close()
			return nil, err
		}
		out = append(out, Exception{
			ID:            id,
			Source:        "door_code",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          CodeLockCodeFailed,
			Severity:      defLock.DefaultSeverity,
			Fixer:         defLock.Fixer,
			State:         StateOpen,
			Title:         defLock.TitleEN,
			Detail:        clipText(strings.TrimSpace(lastErr), 180),
			OneTapActions: defLock.OneTapActions,
			URL:           fmt.Sprintf("/reservations/%d", resID),
			CreatedAt:     updated,
		})
	}
	dcRows.Close()
	if err := dcRows.Err(); err != nil {
		return nil, err
	}

	SortByUrgency(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// SortByUrgency orders exceptions critical -> warning -> info. Within a tier, items
// with a deadline come first (earliest deadline first), then newest first.
func SortByUrgency(items []Exception) {
	rank := func(sev string) int {
		switch sev {
		case SeverityCritical:
			return 0
		case SeverityWarning:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := rank(items[i].Severity), rank(items[j].Severity)
		if ri != rj {
			return ri < rj
		}
		di, dj := items[i].DeadlineAt, items[j].DeadlineAt
		if (di == "") != (dj == "") {
			return di != ""
		}
		if di != dj {
			return di < dj
		}
		return items[i].CreatedAt > items[j].CreatedAt
	})
}

// ListOpenAgentExceptions returns the owner's open agent_exception rows only,
// localized for lang and sorted by SortByUrgency. Returns an empty slice when
// the pool is nil or migration 00031 has not been applied yet.
func ListOpenAgentExceptions(ctx context.Context, pool *pgxpool.Pool, ownerID int64, lang string, limit int) ([]Exception, error) {
	out := []Exception{}
	if pool == nil {
		return out, nil
	}
	ok, err := tableExists(ctx, pool, "agent_exception")
	if err != nil {
		return nil, err
	}
	if !ok {
		return out, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := pool.Query(ctx, `
		SELECT e.id, COALESCE(e.apartment_id, 0), COALESCE(a.internal_name, ''),
		       COALESCE(e.reservation_id, 0), e.code, e.severity,
		       e.summary_cs, e.summary_en, COALESCE(e.deadline_at, ''), COALESCE(e.created_at, '')
		FROM agent_exception e
		LEFT JOIN apartment a ON a.id = e.apartment_id
		WHERE e.owner_user_id = $1 AND e.state = 'open'`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ex Exception
		var sumCS, sumEN string
		if err := rows.Scan(
			&ex.ID, &ex.ApartmentID, &ex.PropertyName, &ex.ReservationID,
			&ex.Code, &ex.Severity, &sumCS, &sumEN, &ex.DeadlineAt, &ex.CreatedAt,
		); err != nil {
			return nil, err
		}
		def, _ := LookupCode(ex.Code)
		ex.Source = "agent_exception"
		ex.OwnerUserID = ownerID
		ex.State = StateOpen
		ex.Fixer = def.Fixer
		ex.OneTapActions = def.OneTapActions
		cs, en := strings.TrimSpace(sumCS), strings.TrimSpace(sumEN)
		switch {
		case lang == "cs" && cs != "":
			ex.Title = cs
		case lang == "cs" && en != "":
			ex.Title = en
		case lang == "cs":
			ex.Title = def.TitleCS
		case en != "":
			ex.Title = en
		default:
			ex.Title = def.TitleEN
		}
		ex.URL = exceptionURL(ex)
		out = append(out, ex)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	SortByUrgency(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func normalizeSeverity(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "error", "danger":
		return SeverityCritical
	case "warning", "warn":
		return SeverityWarning
	case "info":
		return SeverityInfo
	default:
		if fallback != "" {
			return fallback
		}
		return SeverityWarning
	}
}

func exceptionURL(ex Exception) string {
	if ex.ReservationID > 0 {
		return fmt.Sprintf("/reservations/%d", ex.ReservationID)
	}
	if ex.ApartmentID > 0 {
		if ex.Code == CodePoliceSetupIncomplete || ex.Code == CodeFeeRateMissing {
			return fmt.Sprintf("/apartments/%d/reporting", ex.ApartmentID)
		}
		return fmt.Sprintf("/apartments/%d", ex.ApartmentID)
	}
	return "/"
}

func clipText(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
