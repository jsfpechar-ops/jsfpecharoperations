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

const turnoverNoteMax = 280

// resetMovedTurnoverSQL starts a moved cleaning's turnover over: the cleaner's
// progress and any stored note belonged to the old slot.
const resetMovedTurnoverSQL = `UPDATE cleaner_turnover_state
	SET state = 'scheduled', started_at = NULL, ready_at = NULL,
	    issue_reported_at = NULL, issue_note_enc = NULL,
	    revision = revision + 1, updated_at = $2
	WHERE cleaning_event_id = $1`

var (
	errTurnoverAction = errors.New("unknown turnover action")
	errTurnoverNote   = errors.New("turnover note required")
	errTurnoverStale  = errors.New("turnover revision is stale")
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
// properties, inside the card's edit window. found is false when the event is not
// on those properties or outside that window. The parent cleaning_event row is
// locked first, so concurrent taps on one event run one after another and the
// later tap reads the state the earlier one committed.
func SetTurnover(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ids []int64,
	eventID int64, action, note string, at time.Time) (state string, found bool, err error) {
	return setTurnover(ctx, pool, getenv, ids, eventID, action, note, nil, at)
}

// SetTurnoverIfRevision is the cleaner's tap: it applies only when the revision the
// cleaner's page showed still matches the cleaning event, else errTurnoverStale.
func SetTurnoverIfRevision(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ids []int64,
	eventID int64, action, note string, revision int64, at time.Time) (state string, found bool, err error) {
	return setTurnover(ctx, pool, getenv, ids, eventID, action, note, &revision, at)
}

func setTurnover(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ids []int64,
	eventID int64, action, note string, expected *int64, at time.Time) (state string, found bool, err error) {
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
	start, end := turnoverEditWindow(at)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", true, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var apartmentID, currentRev int64
	err = tx.QueryRow(ctx,
		`SELECT apartment_id, revision FROM cleaning_event WHERE id = $1 AND state = 'scheduled' AND apartment_id = ANY($2)
		 AND scheduled_date >= $3 AND scheduled_date < $4 FOR UPDATE`,
		eventID, ids, start, end).Scan(&apartmentID, &currentRev)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if expected != nil && *expected != currentRev {
		return "", true, errTurnoverStale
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

// TurnoverOnDateWithNote is the cleaner's state and encrypted issue note for the
// scheduled cleaning of an apartment on a date. Both come from the same event: the
// newest scheduled one by id. noteEnc is empty when that event has no issue note.
func TurnoverOnDateWithNote(ctx context.Context, pool *pgxpool.Pool, apartmentID int64, date string) (state, noteEnc, reportedAt string, found bool, err error) {
	var sState, sNote, sAt *string
	err = pool.QueryRow(ctx, `SELECT COALESCE(t.state, 'scheduled'), t.issue_note_enc, t.issue_reported_at
		FROM cleaning_event e LEFT JOIN cleaner_turnover_state t ON t.cleaning_event_id = e.id
		WHERE e.apartment_id = $1 AND e.scheduled_date = $2 AND e.state = 'scheduled'
		ORDER BY e.id DESC LIMIT 1`, apartmentID, date).Scan(&sState, &sNote, &sAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	if sState != nil {
		state = *sState
	}
	if sNote != nil {
		noteEnc = *sNote
	}
	if sAt != nil {
		reportedAt = *sAt
	}
	return state, noteEnc, reportedAt, true, nil
}

// TurnoverOnDate is the non-PII turnover state of the scheduled cleaning of an
// apartment on a date, for Leon's stay context. found is false when none is scheduled.
func TurnoverOnDate(ctx context.Context, pool *pgxpool.Pool, apartmentID int64, date string) (state string, found bool, err error) {
	state, _, _, found, err = TurnoverOnDateWithNote(ctx, pool, apartmentID, date)
	return state, found, err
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
		"stale":                "Úklid byl přesunut. Obnovte stránku.",
		"schedule_title":       "Rozpis úklidů",
		"schedule_lead":        "Pouze ke čtení · příštích 30 dní",
		"schedule_refresh":     "Obnovit rozpis",
		"schedule_empty":       "Žádné úklidy.",
		"lang_label":           "Jazyk",
		"back_to_actions":      "Dnešní akce",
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
		"stale":                "The cleaning was moved. Refresh to see the new date before marking ready.",
		"schedule_title":       "Cleaning schedule",
		"schedule_lead":        "Read-only · next 30 days",
		"schedule_refresh":     "Refresh schedule",
		"schedule_empty":       "No cleanings scheduled.",
		"lang_label":           "Language",
		"back_to_actions":      "Open today's actions",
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
