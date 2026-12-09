package cleaning

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

// Turnover states. Only these enum values leave the cleaning package, so Leon's
// stay context can read them without any guest or cleaner personal data.
const (
	TurnoverScheduled  = "scheduled"
	TurnoverInProgress = "in_progress"
	TurnoverReady      = "ready"
	TurnoverIssue      = "issue_reported"
)

// Alerts from TurnoverAlert. Sending them is the job runner's concern.
const (
	AlertNone          = ""
	AlertRemindCleaner = "remind_cleaner_t2h"
	AlertEscalateHost  = "escalate_host_t45m"
)

const turnoverNoteMax = 280

var (
	errTurnoverAction = errors.New("unknown turnover action")
	errTurnoverNote   = errors.New("turnover note required")
)

// turnoverNext applies one cleaner tap. A tap that does not fit the current state
// returns the state unchanged, so a double tap or a stale page is harmless.
func turnoverNext(state, action string) string {
	switch {
	case action == "start" && state == TurnoverScheduled:
		return TurnoverInProgress
	case action == "ready" && (state == TurnoverScheduled || state == TurnoverInProgress || state == TurnoverIssue):
		return TurnoverReady
	case action == "issue":
		return TurnoverIssue
	}
	return state
}

// SetTurnover applies a cleaner tap to a scheduled cleaning on one of the share's
// properties. found is false when the event is not on those properties. The issue
// note is encrypted before it is written, and no external call happens here.
func SetTurnover(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ids []int64,
	eventID int64, action, note string, at time.Time) (state string, found bool, err error) {
	switch action {
	case "start", "ready", "issue":
	default:
		return "", false, errTurnoverAction
	}
	note = strings.TrimSpace(note)
	if action == "issue" && note == "" {
		return "", true, errTurnoverNote
	}
	if len([]rune(note)) > turnoverNoteMax {
		note = string([]rune(note)[:turnoverNoteMax])
	}
	var apartmentID int64
	err = pool.QueryRow(ctx,
		`SELECT apartment_id FROM cleaning_event WHERE id = $1 AND state = 'scheduled' AND apartment_id = ANY($2)`,
		eventID, ids).Scan(&apartmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}

	var noteEnc *string
	if action == "issue" {
		keys, err := secure.LoadDataKeys(getenv)
		if err != nil {
			return "", true, err
		}
		enc, err := keys.EncryptString(note)
		if err != nil {
			return "", true, err
		}
		noteEnc = &enc
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", true, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current := TurnoverScheduled
	err = tx.QueryRow(ctx,
		`SELECT state FROM cleaner_turnover_state WHERE cleaning_event_id = $1 FOR UPDATE`, eventID).Scan(&current)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", true, err
	}
	next := turnoverNext(current, action)
	if next == current && action != "issue" {
		return current, true, nil
	}

	ts := stamp(at)
	var startedAt, readyAt, issueAt *string
	switch next {
	case TurnoverInProgress:
		startedAt = &ts
	case TurnoverReady:
		readyAt = &ts
	case TurnoverIssue:
		issueAt = &ts
	}
	_, err = tx.Exec(ctx, `INSERT INTO cleaner_turnover_state
		(cleaning_event_id, state, started_at, ready_at, issue_reported_at, issue_note_enc, revision, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 1, $7)
		ON CONFLICT (cleaning_event_id) DO UPDATE SET state = EXCLUDED.state,
		  started_at = COALESCE(EXCLUDED.started_at, cleaner_turnover_state.started_at),
		  ready_at = COALESCE(EXCLUDED.ready_at, cleaner_turnover_state.ready_at),
		  issue_reported_at = COALESCE(EXCLUDED.issue_reported_at, cleaner_turnover_state.issue_reported_at),
		  issue_note_enc = COALESCE(EXCLUDED.issue_note_enc, cleaner_turnover_state.issue_note_enc),
		  revision = cleaner_turnover_state.revision + 1, updated_at = EXCLUDED.updated_at`,
		eventID, next, startedAt, readyAt, issueAt, noteEnc, ts)
	if err != nil {
		return "", true, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", true, err
	}
	return next, true, nil
}

// TurnoverStates returns the turnover state of each event id. An event without a
// row is TurnoverScheduled.
func TurnoverStates(ctx context.Context, pool *pgxpool.Pool, eventIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(eventIDs))
	rows, err := pool.Query(ctx, `SELECT e.id, COALESCE(t.state, 'scheduled')
		FROM cleaning_event e LEFT JOIN cleaner_turnover_state t ON t.cleaning_event_id = e.id
		WHERE e.id = ANY($1)`, eventIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var state string
		if err := rows.Scan(&id, &state); err != nil {
			return nil, err
		}
		out[id] = state
	}
	return out, rows.Err()
}

// TurnoverOnDate is the non-PII turnover state of the scheduled cleaning of an
// apartment on a date, for Leon's stay context. found is false when none is scheduled.
func TurnoverOnDate(ctx context.Context, pool *pgxpool.Pool, apartmentID int64, date string) (state string, found bool, err error) {
	err = pool.QueryRow(ctx, `SELECT COALESCE(t.state, 'scheduled')
		FROM cleaning_event e LEFT JOIN cleaner_turnover_state t ON t.cleaning_event_id = e.id
		WHERE e.apartment_id = $1 AND e.scheduled_date = $2 AND e.state = 'scheduled'
		ORDER BY e.id DESC LIMIT 1`, apartmentID, date).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return state, err == nil, err
}

// TurnoverAlert decides the gentle T-2h reminder and the T-45m escalation for one
// cleaning. A ready cleaning never alerts. checkin is the guest arrival instant.
func TurnoverAlert(state string, checkin, now time.Time) string {
	switch {
	case state == TurnoverReady:
		return AlertNone
	case !now.Before(checkin.Add(-45 * time.Minute)):
		return AlertEscalateHost
	case state == TurnoverScheduled && !now.Before(checkin.Add(-2*time.Hour)):
		return AlertRemindCleaner
	}
	return AlertNone
}

var turnoverCopy = map[string]map[string]string{
	"cs": {
		"title":                "Úklid",
		"lead":                 "Klepněte na stav, jakmile budete na místě.",
		"start":                "Začínám úklid",
		"ready":                "Hotovo, připraveno",
		"issue_summary":        "Nahlásit problém",
		"note_label":           "Co se stalo? (krátce)",
		"note_submit":          "Odeslat hlášení",
		"note_required":        "Napište prosím krátkou poznámku.",
		"saved":                "Uloženo.",
		"state_scheduled":      "Čeká na úklid",
		"state_in_progress":    "Úklid probíhá",
		"state_ready":          "Hotovo a připraveno",
		"state_issue_reported": "Problém nahlášen",
		"code":                 "Kód",
		"empty":                "Žádný úklid v příštích dnech.",
	},
	"en": {
		"title":                "Cleaning",
		"lead":                 "Tap the status as you go.",
		"start":                "Started",
		"ready":                "Clean & Ready",
		"issue_summary":        "Report issue",
		"note_label":           "What happened? (short note)",
		"note_submit":          "Send report",
		"note_required":        "Please add a short note.",
		"saved":                "Saved.",
		"state_scheduled":      "Waiting to clean",
		"state_in_progress":    "Cleaning in progress",
		"state_ready":          "Clean and ready",
		"state_issue_reported": "Issue reported",
		"code":                 "Code",
		"empty":                "No cleanings in the next few days.",
	},
}

// turnoverText is the copy for a key, falling back to English for other languages.
func turnoverText(lang, key string) string {
	if m, ok := turnoverCopy[lang]; ok {
		if s, ok := m[key]; ok {
			return s
		}
	}
	return turnoverCopy["en"][key]
}
