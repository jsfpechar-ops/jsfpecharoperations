// Package exceptions implements the canonical operational exception engine
// (plan Workstream E in docs/plans/autopilot-agentic.md).
//
// Every host-facing problem — calendar feed faults, stay overlaps, missing
// guest registration, UbyPort rejections, door-code failures, and escalated
// Leon guest questions — normalizes into one fixed 12-code catalogue with a
// pinned state machine, localized CS/EN copy, fixer attribution, and one-tap
// action suggestions. Zero guest passport PII is ever stored or returned.
package exceptions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Exception lifecycle states (agent_exception.state).
const (
	StateOpen     = "open"
	StateSnoozed  = "snoozed"
	StateResolved = "resolved"
	StateExpired  = "expired"
)

// Severity levels in descending urgency order.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Fixed 12-code operational exception catalogue.
const (
	CodeFeedBroken            = "feed_broken"
	CodeDatesOverlap          = "dates_overlap"
	CodeGuestDataMissing      = "guest_data_missing"
	CodeGuestCannotComplete   = "guest_cannot_complete"
	CodeDocumentUnclear       = "document_unclear"
	CodeFilingRejected        = "filing_rejected"
	CodeFilingUnanswered      = "filing_unanswered"
	CodeFeeRateMissing        = "fee_rate_missing"
	CodePoliceSetupIncomplete = "police_setup_incomplete"
	CodeLockCodeFailed        = "lock_code_failed"
	CodeAutopilotPaused       = "autopilot_paused"
	CodeLeonQuestionEscalated = "leon_question_escalated"
)

// Transitions pins every legal state transition for agent_exception.state.
var Transitions = map[string][]string{
	StateOpen:     {StateExpired, StateResolved, StateSnoozed},
	StateSnoozed:  {StateExpired, StateOpen, StateResolved},
	StateResolved: {},
	StateExpired:  {},
}

// CanTransition reports whether moving an exception from -> to is permitted.
func CanTransition(from, to string) bool {
	for _, next := range Transitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// CodeDef describes one canonical exception type.
type CodeDef struct {
	Code            string   `json:"code"`
	DefaultSeverity string   `json:"default_severity"`
	Fixer           string   `json:"fixer"` // "host" | "guest" | "system"
	TitleCS         string   `json:"title_cs"`
	TitleEN         string   `json:"title_en"`
	OneTapActions   []string `json:"one_tap_actions"`
}

// Catalogue is the fixed, owner-approved list of operational exception codes.
var Catalogue = map[string]CodeDef{
	CodeFeedBroken: {
		Code: CodeFeedBroken, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Kalendář se nepodařilo načíst", TitleEN: "Calendar feed sync failing",
		OneTapActions: []string{"sync_calendars", "open_feed_settings"},
	},
	CodeDatesOverlap: {
		Code: CodeDatesOverlap, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Překrývající se pobyty", TitleEN: "Overlapping stays detected",
		OneTapActions: []string{"update_stay", "cancel_stay"},
	},
	CodeGuestDataMissing: {
		Code: CodeGuestDataMissing, DefaultSeverity: SeverityWarning, Fixer: "guest",
		TitleCS: "Chybí registrace hosta před lhůtou", TitleEN: "Guest registration incomplete near deadline",
		OneTapActions: []string{"show_guest_link", "draft_guest_message"},
	},
	CodeGuestCannotComplete: {
		Code: CodeGuestCannotComplete, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Host nemohl dokončit registraci", TitleEN: "Guest reported unable to complete form",
		OneTapActions: []string{"enter_guest_data"},
	},
	CodeDocumentUnclear: {
		Code: CodeDocumentUnclear, DefaultSeverity: SeverityWarning, Fixer: "guest",
		TitleCS: "Údaje z dokladu nesouhlasí", TitleEN: "Document scan disagrees with typed fields",
		OneTapActions: []string{"review_guest_data"},
	},
	CodeFilingRejected: {
		Code: CodeFilingRejected, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "UbyPort odmítl hlášení", TitleEN: "UbyPort rejected guest filing",
		OneTapActions: []string{"review_filing_error", "refile_stay"},
	},
	CodeFilingUnanswered: {
		Code: CodeFilingUnanswered, DefaultSeverity: SeverityCritical, Fixer: "system",
		TitleCS: "Hlášení do UbyPortu čeká bez potvrzení", TitleEN: "UbyPort filing unanswered near deadline",
		OneTapActions: []string{"retry_filing", "file_by_hand"},
	},
	CodeFeeRateMissing: {
		Code: CodeFeeRateMissing, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Chybí sazba poplatku z pobytu", TitleEN: "Municipal stay-fee rate is missing",
		OneTapActions: []string{"set_stay_fee_rate"},
	},
	CodePoliceSetupIncomplete: {
		Code: CodePoliceSetupIncomplete, DefaultSeverity: SeverityCritical, Fixer: "host",
		TitleCS: "Neúplné nebo neplatné přihlášení do UbyPortu", TitleEN: "UbyPort credentials missing or refused",
		OneTapActions: []string{"open_police_setup"},
	},
	CodeLockCodeFailed: {
		Code: CodeLockCodeFailed, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Kód chytrého zámku se nepodařilo vytvořit", TitleEN: "Smart-lock door code failed",
		OneTapActions: []string{"queue_door_code", "send_manual_code"},
	},
	CodeAutopilotPaused: {
		Code: CodeAutopilotPaused, DefaultSeverity: SeverityWarning, Fixer: "host",
		TitleCS: "Autopilot byl pozastaven", TitleEN: "Property autopilot paused for review",
		OneTapActions: []string{"review_standing_instruction"},
	},
	CodeLeonQuestionEscalated: {
		Code: CodeLeonQuestionEscalated, DefaultSeverity: SeverityInfo, Fixer: "host",
		TitleCS: "Leon předal dotaz hosta", TitleEN: "Leon escalated a guest question",
		OneTapActions: []string{"reply_guest_question", "upsert_guide_card"},
	},
}

// LookupCode returns the canonical definition for code.
func LookupCode(code string) (CodeDef, bool) {
	d, ok := Catalogue[strings.TrimSpace(code)]
	return d, ok
}

// MapAlertKindToCode maps existing alert.kind values into the 12-code catalogue.
func MapAlertKindToCode(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "ical_sync_failed", "ical_feed_broken", "feed_broken":
		return CodeFeedBroken
	case "double_booking", "dates_overlap":
		return CodeDatesOverlap
	case "guest_incomplete_checkin", "deadline_at_risk", "guest_data_missing", "missing_guests":
		return CodeGuestDataMissing
	case "guest_cannot_complete":
		return CodeGuestCannotComplete
	case "document_unclear":
		return CodeDocumentUnclear
	case "submission_rejected", "guest_record_unreadable", "duplicate_guest_in_stay", "filing_rejected":
		return CodeFilingRejected
	case "submission_transport", "submission_outcome_unknown", "filing_stalled", "sweep_failed", "filing_unanswered":
		return CodeFilingUnanswered
	case "fee_rate_missing":
		return CodeFeeRateMissing
	case "ubyport_auth_failed", "apartment_setup", "police_setup_incomplete":
		return CodePoliceSetupIncomplete
	case "door_code_failed", "lock_code_failed", "ttlock_auth_failed", "door_code_problem":
		return CodeLockCodeFailed
	case "autopilot_paused":
		return CodeAutopilotPaused
	case "leon_question", "leon_question_escalated":
		return CodeLeonQuestionEscalated
	default:
		return CodeAutopilotPaused
	}
}

// Exception is one unified operational item surfaced to the host, Havel, or MCP.
type Exception struct {
	ID            int64    `json:"id"`
	Source        string   `json:"source"` // "agent_exception" | "alert" | "guest_question" | "door_code"
	OwnerUserID   int64    `json:"owner_user_id"`
	ApartmentID   int64    `json:"apartment_id,omitempty"`
	PropertyName  string   `json:"property_name,omitempty"`
	ReservationID int64    `json:"reservation_id,omitempty"`
	Code          string   `json:"code"`
	DedupeKey     string   `json:"dedupe_key"`
	State         string   `json:"state"`
	Severity      string   `json:"severity"`
	Fixer         string   `json:"fixer"`
	SummaryCS     string   `json:"summary_cs"`
	SummaryEN     string   `json:"summary_en"`
	DeadlineAt    string   `json:"deadline_at,omitempty"`
	ProposalID    string   `json:"proposal_id,omitempty"`
	OneTapActions []string `json:"one_tap_actions"`
	URL           string   `json:"url,omitempty"`
	CreatedAt     string   `json:"created_at"`
}

// RaiseInput creates or refreshes an open row in agent_exception.
type RaiseInput struct {
	OwnerUserID   int64
	ApartmentID   *int64
	ReservationID *int64
	Code          string
	DedupeKey     string
	Severity      string
	SummaryCS     string
	SummaryEN     string
	DeadlineAt    string
	ProposalID    string
}

var ErrTableNotReady = errors.New("exceptions: agent_exception table is not migrated yet")

func tableExists(ctx context.Context, pool *pgxpool.Pool, name string) (bool, error) {
	if pool == nil {
		return false, errors.New("exceptions: pool is nil")
	}
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, "public."+name).Scan(&reg); err != nil {
		return false, err
	}
	return reg != nil && *reg != "", nil
}

// Raise idempotently opens or refreshes an operational exception in agent_exception.
func Raise(ctx context.Context, pool *pgxpool.Pool, in RaiseInput, now time.Time) (int64, error) {
	if in.OwnerUserID <= 0 {
		return 0, errors.New("exceptions: owner_user_id is required")
	}
	def, ok := LookupCode(in.Code)
	if !ok {
		return 0, fmt.Errorf("exceptions: unknown code %q", in.Code)
	}
	if strings.TrimSpace(in.DedupeKey) == "" {
		return 0, errors.New("exceptions: dedupe_key is required")
	}
	exists, err := tableExists(ctx, pool, "agent_exception")
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrTableNotReady
	}
	sev := strings.TrimSpace(in.Severity)
	if sev == "" {
		sev = def.DefaultSeverity
	}
	sumCS := strings.TrimSpace(in.SummaryCS)
	if sumCS == "" {
		sumCS = def.TitleCS
	}
	sumEN := strings.TrimSpace(in.SummaryEN)
	if sumEN == "" {
		sumEN = def.TitleEN
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	var id int64
	err = pool.QueryRow(ctx, `
		INSERT INTO agent_exception (
			owner_user_id, apartment_id, reservation_id, code, dedupe_key,
			state, severity, summary_cs, summary_en, deadline_at, proposal_id,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, 'open', $6, $7, $8, NULLIF($9,''), NULLIF($10,''), $11, $11)
		ON CONFLICT (owner_user_id, dedupe_key) WHERE state IN ('open', 'snoozed')
		DO UPDATE SET
			severity = EXCLUDED.severity,
			summary_cs = EXCLUDED.summary_cs,
			summary_en = EXCLUDED.summary_en,
			deadline_at = COALESCE(EXCLUDED.deadline_at, agent_exception.deadline_at),
			proposal_id = COALESCE(EXCLUDED.proposal_id, agent_exception.proposal_id),
			updated_at = EXCLUDED.updated_at
		RETURNING id`,
		in.OwnerUserID, in.ApartmentID, in.ReservationID, def.Code, strings.TrimSpace(in.DedupeKey),
		sev, sumCS, sumEN, strings.TrimSpace(in.DeadlineAt), strings.TrimSpace(in.ProposalID), ts,
	).Scan(&id)
	return id, err
}

// Transition moves an owner-scoped agent_exception to toState if permitted by Transitions.
func Transition(ctx context.Context, pool *pgxpool.Pool, ownerID, exceptionID int64, toState, actor, snoozedUntil string, now time.Time) error {
	if ownerID <= 0 || exceptionID <= 0 {
		return errors.New("exceptions: invalid owner or exception id")
	}
	exists, err := tableExists(ctx, pool, "agent_exception")
	if err != nil {
		return err
	}
	if !exists {
		return ErrTableNotReady
	}
	var current string
	err = pool.QueryRow(ctx,
		`SELECT state FROM agent_exception WHERE id = $1 AND owner_user_id = $2`,
		exceptionID, ownerID,
	).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("exceptions: not found")
	}
	if err != nil {
		return err
	}
	if !CanTransition(current, toState) {
		return fmt.Errorf("exceptions: illegal transition %s -> %s", current, toState)
	}
	ts := now.UTC().Format("2006-01-02T15:04:05+00:00")
	switch toState {
	case StateResolved:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = $3, resolved_at = $4, resolved_by_actor = $5, updated_at = $4
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, toState, ts, strings.TrimSpace(actor))
	case StateSnoozed:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = $3, snoozed_until = NULLIF($4,''), updated_at = $5
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, toState, strings.TrimSpace(snoozedUntil), ts)
	default:
		_, err = pool.Exec(ctx,
			`UPDATE agent_exception SET state = $3, updated_at = $4
			 WHERE id = $1 AND owner_user_id = $2`,
			exceptionID, ownerID, toState, ts)
	}
	return err
}

// ListUnified returns the owner's active operational exceptions across both
// existing tables (alert, guest_question, door_code) and agent_exception (when
// migrated), normalized into the fixed 12-code catalogue and sorted by urgency.
func ListUnified(ctx context.Context, pool *pgxpool.Pool, ownerID int64, limit int) ([]Exception, error) {
	if pool == nil {
		return nil, errors.New("exceptions: pool is nil")
	}
	if ownerID <= 0 {
		return nil, errors.New("exceptions: owner_user_id is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}

	seen := map[string]bool{}
	var out []Exception

	// 1. Native agent_exception rows when migration 00031 is applied.
	if hasNative, err := tableExists(ctx, pool, "agent_exception"); err == nil && hasNative {
		rows, qerr := pool.Query(ctx, `
			SELECT e.id, COALESCE(e.apartment_id, 0), COALESCE(a.internal_name, ''),
			       COALESCE(e.reservation_id, 0), e.code, e.dedupe_key, e.state,
			       e.severity, e.summary_cs, e.summary_en, COALESCE(e.deadline_at, ''),
			       COALESCE(e.proposal_id, ''), e.created_at
			FROM agent_exception e
			LEFT JOIN apartment a ON a.id = e.apartment_id
			WHERE e.owner_user_id = $1 AND e.state = 'open'
			ORDER BY e.id DESC LIMIT $2`, ownerID, limit)
		if qerr == nil {
			defer rows.Close()
			for rows.Next() {
				var ex Exception
				ex.Source = "agent_exception"
				ex.OwnerUserID = ownerID
				if err := rows.Scan(
					&ex.ID, &ex.ApartmentID, &ex.PropertyName, &ex.ReservationID,
					&ex.Code, &ex.DedupeKey, &ex.State, &ex.Severity,
					&ex.SummaryCS, &ex.SummaryEN, &ex.DeadlineAt, &ex.ProposalID, &ex.CreatedAt,
				); err != nil {
					return nil, err
				}
				if def, ok := LookupCode(ex.Code); ok {
					ex.Fixer = def.Fixer
					ex.OneTapActions = def.OneTapActions
				}
				ex.URL = exceptionURL(ex)
				seen[ex.DedupeKey] = true
				out = append(out, ex)
			}
		}
	}

	// 2. Open host alerts from today's production alert table.
	aRows, err := pool.Query(ctx, `
		SELECT al.id, COALESCE(al.apartment_id, 0), COALESCE(a.internal_name, ''),
		       COALESCE(al.reservation_id, 0), COALESCE(al.kind, ''), COALESCE(al.dedupe_key, ''),
		       COALESCE(al.level, 'warning'), COALESCE(al.message, ''), COALESCE(al.created_at, '')
		FROM alert al
		LEFT JOIN apartment a ON a.id = al.apartment_id
		WHERE al.owner_user_id = $1
		  AND al.resolved_at IS NULL
		  AND COALESCE(al.user_dismissed, 0) = 0
		ORDER BY al.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer aRows.Close()
	for aRows.Next() {
		var id, aptID, resID int64
		var aptName, kind, dkey, level, msg, created string
		if err := aRows.Scan(&id, &aptID, &aptName, &resID, &kind, &dkey, &level, &msg, &created); err != nil {
			return nil, err
		}
		if dkey == "" {
			dkey = fmt.Sprintf("alert:%d", id)
		}
		if seen[dkey] {
			continue
		}
		code := MapAlertKindToCode(kind)
		def, _ := LookupCode(code)
		sev := normalizeSeverity(level, def.DefaultSeverity)
		sumEN := strings.TrimSpace(msg)
		if sumEN == "" {
			sumEN = def.TitleEN
		}
		sumCS := strings.TrimSpace(msg)
		if sumCS == "" {
			sumCS = def.TitleCS
		}
		ex := Exception{
			ID:            id,
			Source:        "alert",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          code,
			DedupeKey:     dkey,
			State:         StateOpen,
			Severity:      sev,
			Fixer:         def.Fixer,
			SummaryCS:     sumCS,
			SummaryEN:     sumEN,
			OneTapActions: def.OneTapActions,
			CreatedAt:     created,
		}
		ex.URL = exceptionURL(ex)
		seen[dkey] = true
		out = append(out, ex)
	}
	if err := aRows.Err(); err != nil {
		return nil, err
	}

	// 3. Open escalated Leon guest questions.
	qRows, err := pool.Query(ctx, `
		SELECT q.id, q.apartment_id, a.internal_name, COALESCE(q.reservation_id, 0),
		       COALESCE(q.summary, ''), COALESCE(q.created_at, '')
		FROM guest_question q
		JOIN apartment a ON a.id = q.apartment_id
		WHERE a.owner_user_id = $1 AND q.status = 'open'
		ORDER BY q.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer qRows.Close()
	for qRows.Next() {
		var id, aptID, resID int64
		var aptName, summary, created string
		if err := qRows.Scan(&id, &aptID, &aptName, &resID, &summary, &created); err != nil {
			return nil, err
		}
		dkey := fmt.Sprintf("leon_question:%d", id)
		if seen[dkey] {
			continue
		}
		def := Catalogue[CodeLeonQuestionEscalated]
		s := clipText(summary, 180)
		if s == "" {
			s = def.TitleEN
		}
		ex := Exception{
			ID:            id,
			Source:        "guest_question",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          CodeLeonQuestionEscalated,
			DedupeKey:     dkey,
			State:         StateOpen,
			Severity:      def.DefaultSeverity,
			Fixer:         def.Fixer,
			SummaryCS:     s,
			SummaryEN:     s,
			OneTapActions: def.OneTapActions,
			URL:           fmt.Sprintf("/apartments/%d/leon", aptID),
			CreatedAt:     created,
		}
		seen[dkey] = true
		out = append(out, ex)
	}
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
	defer dcRows.Close()
	for dcRows.Next() {
		var id, aptID, resID int64
		var aptName, lastErr, updated string
		if err := dcRows.Scan(&id, &aptID, &aptName, &resID, &lastErr, &updated); err != nil {
			return nil, err
		}
		dkey := fmt.Sprintf("lock_code_failed:%d", resID)
		if seen[dkey] {
			continue
		}
		def := Catalogue[CodeLockCodeFailed]
		ex := Exception{
			ID:            id,
			Source:        "door_code",
			OwnerUserID:   ownerID,
			ApartmentID:   aptID,
			PropertyName:  aptName,
			ReservationID: resID,
			Code:          CodeLockCodeFailed,
			DedupeKey:     dkey,
			State:         StateOpen,
			Severity:      def.DefaultSeverity,
			Fixer:         def.Fixer,
			SummaryCS:     def.TitleCS,
			SummaryEN:     def.TitleEN,
			OneTapActions: def.OneTapActions,
			URL:           fmt.Sprintf("/reservations/%d", resID),
			CreatedAt:     updated,
		}
		if strings.TrimSpace(lastErr) != "" {
			ex.SummaryEN += " (" + clipText(lastErr, 60) + ")"
			ex.SummaryCS += " (" + clipText(lastErr, 60) + ")"
		}
		seen[dkey] = true
		out = append(out, ex)
	}
	if err := dcRows.Err(); err != nil {
		return nil, err
	}

	SortByUrgency(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// SortByUrgency orders exceptions critical -> warning -> info, then newest first.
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
		return items[i].CreatedAt > items[j].CreatedAt
	})
}

func normalizeSeverity(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "error":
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
	if ex.Code == CodeLeonQuestionEscalated && ex.ApartmentID > 0 {
		return fmt.Sprintf("/apartments/%d/leon", ex.ApartmentID)
	}
	if ex.ReservationID > 0 {
		return fmt.Sprintf("/reservations/%d", ex.ReservationID)
	}
	if ex.ApartmentID > 0 {
		return fmt.Sprintf("/apartments/%d", ex.ApartmentID)
	}
	return "/"
}

func clipText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
