package cleaning

import (
	"context"
	"testing"
)

func TestTurnoverOnDateWithNoteReturnsSameEventPG(t *testing.T) {
	pool, _, _, eventID := turnoverFixture(t)
	ctx := context.Background()
	var apartmentID int64
	var date string
	if err := pool.QueryRow(ctx, `SELECT apartment_id, scheduled_date FROM cleaning_event WHERE id = $1`, eventID).Scan(&apartmentID, &date); err != nil {
		t.Fatal(err)
	}
	var newID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO cleaning_event (apartment_id, scheduled_date, overridden, updated_at, created_at)
		 VALUES ($1, $2, 1, $3, $3) RETURNING id`, apartmentID, date, stamp(goldenNow)).Scan(&newID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO cleaner_turnover_state (cleaning_event_id, state, issue_reported_at, issue_note_enc, revision, updated_at)
		 VALUES ($1, 'issue_reported', $2, 'older-note', 1, $2)
		 ON CONFLICT (cleaning_event_id) DO UPDATE SET state = 'issue_reported', issue_note_enc = 'older-note'`,
		eventID, stamp(goldenNow)); err != nil {
		t.Fatal(err)
	}

	state, noteEnc, _, found, err := TurnoverOnDateWithNote(ctx, pool, apartmentID, date)
	if err != nil || !found || state != TurnoverScheduled || noteEnc != "" {
		t.Fatalf("newest event without a turnover row: state=%q note=%q found=%v err=%v, want scheduled and no note", state, noteEnc, found, err)
	}

	if _, err := pool.Exec(ctx,
		`INSERT INTO cleaner_turnover_state (cleaning_event_id, state, issue_reported_at, issue_note_enc, revision, updated_at)
		 VALUES ($1, 'issue_reported', $2, 'newer-note', 1, $2)`, newID, stamp(goldenNow)); err != nil {
		t.Fatal(err)
	}
	state, noteEnc, _, found, err = TurnoverOnDateWithNote(ctx, pool, apartmentID, date)
	if err != nil || !found || state != TurnoverIssue || noteEnc != "newer-note" {
		t.Fatalf("newest event with turnover row: state=%q note=%q found=%v err=%v, want issue_reported and newer-note", state, noteEnc, found, err)
	}
}
