package cleaning

import (
	"context"
	"strconv"
	"testing"
)

// TestSaveEventMovedDateAtomicallyResetsTurnoverPG verifies that moving the
// cleaner's scheduled_date through saveEvent commits the event UPDATE and the
// turnover reset in one transaction: the cleaner's progress and any stored
// note are cleared together with the reschedule, and a late tap committed
// between the two writes cannot survive as a stale status.
func TestSaveEventMovedDateAtomicallyResetsTurnoverPG(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()

	var apartmentID, startRev int64
	var oldDate string
	if err := pool.QueryRow(ctx,
		`SELECT apartment_id, scheduled_date, revision FROM cleaning_event WHERE id = $1`, eventID).
		Scan(&apartmentID, &oldDate, &startRev); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "issue", "Door sticks", startRev, goldenNow); err != nil {
		t.Fatal(err)
	}
	var tState string
	if err := pool.QueryRow(ctx,
		`SELECT state FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).Scan(&tState); err != nil {
		t.Fatal(err)
	}
	if tState != TurnoverIssue {
		t.Fatalf("precondition: turnover state %q, want issue_reported", tState)
	}

	existing, err := eventFor(ctx, pool, i64(1), eventID)
	if err != nil || existing == nil {
		t.Fatalf("eventFor: %v (nil=%v)", err, existing == nil)
	}
	newDate := "2026-05-20"
	if newDate == oldDate {
		newDate = "2026-05-21"
	}
	s := &hostServer{pool: pool, getenv: getenv}
	got, key, err := s.saveEvent(ctx, apartmentID, map[string]string{
		"apartment_id":   i64str(apartmentID),
		"scheduled_date": newDate,
		"revision":       i64str(existing.Revision),
	}, existing, goldenNow)
	if err != nil || key != "" || got != eventID {
		t.Fatalf("saveEvent id=%d key=%q err=%v, want id=%d key='' err=nil", got, key, err, eventID)
	}

	var gotDate, gotState string
	var gotRev int64
	if err := pool.QueryRow(ctx,
		`SELECT scheduled_date, revision, state FROM cleaning_event WHERE id = $1`, eventID).
		Scan(&gotDate, &gotRev, &gotState); err != nil {
		t.Fatal(err)
	}
	if gotDate != newDate || gotRev != existing.Revision+1 || gotState != "scheduled" {
		t.Fatalf("after save: date=%q rev=%d state=%q, want %q/%d/scheduled", gotDate, gotRev, gotState, newDate, existing.Revision+1)
	}

	var afterState string
	var afterNote *string
	if err := pool.QueryRow(ctx,
		`SELECT state, issue_note_enc FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).
		Scan(&afterState, &afterNote); err != nil {
		t.Fatal(err)
	}
	if afterState != TurnoverScheduled || afterNote != nil {
		t.Fatalf("after save: turnover state=%q note_set=%v, want scheduled and no note (atomic reset)", afterState, afterNote != nil)
	}
}

// TestSaveEventSameDayUnitMoveResetsTurnoverPG verifies that a same-day
// apartment move through saveEvent resets the cleaner's turnover state and
// note. Before the fix, reset only fired on a date change, so Ready/notes
// could follow the event onto a different property.
func TestSaveEventSameDayUnitMoveResetsTurnoverPG(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()

	var oldApartmentID, startRev int64
	var day string
	if err := pool.QueryRow(ctx,
		`SELECT apartment_id, scheduled_date, revision FROM cleaning_event WHERE id = $1`, eventID).
		Scan(&oldApartmentID, &day, &startRev); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "issue", "Lamp broken", startRev, goldenNow); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx,
		`UPDATE cleaning_event SET source_reservation_id = NULL, overridden = 1,
		        revision = revision + 1, updated_at = $1 WHERE id = $2`,
		stamp(goldenNow), eventID); err != nil {
		t.Fatal(err)
	}

	var newApartmentID int64
	if err := pool.QueryRow(ctx,
		`SELECT id FROM apartment WHERE owner_user_id = 1 AND active = 1 AND archived_at IS NULL AND id <> $1
		 ORDER BY id LIMIT 1`, oldApartmentID).Scan(&newApartmentID); err != nil {
		t.Fatalf("no sibling apartment for same-day move: %v", err)
	}

	existing, err := eventFor(ctx, pool, i64(1), eventID)
	if err != nil || existing == nil {
		t.Fatalf("eventFor: %v (nil=%v)", err, existing == nil)
	}
	s := &hostServer{pool: pool, getenv: getenv}
	got, key, err := s.saveEvent(ctx, newApartmentID, map[string]string{
		"apartment_id":   i64str(newApartmentID),
		"scheduled_date": day,
		"revision":       i64str(existing.Revision),
	}, existing, goldenNow)
	if err != nil || key != "" || got != eventID {
		t.Fatalf("saveEvent id=%d key=%q err=%v, want id=%d key='' err=nil", got, key, err, eventID)
	}

	var gotApartment int64
	if err := pool.QueryRow(ctx,
		`SELECT apartment_id FROM cleaning_event WHERE id = $1`, eventID).Scan(&gotApartment); err != nil {
		t.Fatal(err)
	}
	if gotApartment != newApartmentID {
		t.Fatalf("after same-day unit move: apartment=%d, want %d", gotApartment, newApartmentID)
	}

	var afterState string
	var afterNote *string
	if err := pool.QueryRow(ctx,
		`SELECT state, issue_note_enc FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).
		Scan(&afterState, &afterNote); err != nil {
		t.Fatal(err)
	}
	if afterState != TurnoverScheduled || afterNote != nil {
		t.Fatalf("after same-day unit move: turnover state=%q note_set=%v, want scheduled and no note", afterState, afterNote != nil)
	}
}

// TestReconcileResetsTurnoverOnSameDayUnitMovePG verifies that the batched
// reconcile CTE resets the cleaner's turnover state when a stay's apartment_id
// changes but its date_to does not. Before the fix the reset predicate
// required a date change, so Ready/notes could follow the event onto a
// different property. An overridden scheduled_date is still preserved.
func TestReconcileResetsTurnoverOnSameDayUnitMovePG(t *testing.T) {
	pool, getenv, ids, eventID := turnoverFixture(t)
	ctx := context.Background()

	var startRev, resID int64
	var oldApartmentID int64
	var day string
	if err := pool.QueryRow(ctx,
		`SELECT apartment_id, scheduled_date, revision, source_reservation_id
		   FROM cleaning_event WHERE id = $1`, eventID).
		Scan(&oldApartmentID, &day, &startRev, &resID); err != nil {
		t.Fatal(err)
	}
	if resID == 0 {
		t.Fatal("fixture precondition: cleaning event must be stay-linked (reconcile ignores manual events)")
	}
	if _, _, err := SetTurnoverIfRevision(ctx, pool, getenv, ids, eventID, "issue", "Door sticks", startRev, goldenNow); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE cleaning_event SET overridden = 1, scheduled_date = $1, revision = revision + 1, updated_at = $2
		  WHERE id = $3`, day, stamp(goldenNow), eventID); err != nil {
		t.Fatal(err)
	}

	var newApartmentID int64
	if err := pool.QueryRow(ctx,
		`SELECT id FROM apartment WHERE owner_user_id = 1 AND active = 1 AND archived_at IS NULL AND id <> $1
		 ORDER BY id LIMIT 1`, oldApartmentID).Scan(&newApartmentID); err != nil {
		t.Fatalf("no sibling apartment for same-day move: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE reservation SET apartment_id = $1 WHERE id = $2`, newApartmentID, resID); err != nil {
		t.Fatal(err)
	}

	if err := reconcile(ctx, pool, i64(1), goldenNow); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	var gotApartment int64
	var gotScheduled string
	if err := pool.QueryRow(ctx,
		`SELECT apartment_id, scheduled_date FROM cleaning_event WHERE id = $1`, eventID).
		Scan(&gotApartment, &gotScheduled); err != nil {
		t.Fatal(err)
	}
	if gotApartment != newApartmentID {
		t.Fatalf("reconcile did not move event: apartment=%d, want %d", gotApartment, newApartmentID)
	}
	if gotScheduled != day {
		t.Fatalf("overridden scheduled_date not preserved: got %q, want %q", gotScheduled, day)
	}

	var afterState string
	var afterNote *string
	if err := pool.QueryRow(ctx,
		`SELECT state, issue_note_enc FROM cleaner_turnover_state WHERE cleaning_event_id = $1`, eventID).
		Scan(&afterState, &afterNote); err != nil {
		t.Fatal(err)
	}
	if afterState != TurnoverScheduled || afterNote != nil {
		t.Fatalf("after same-day unit move through reconcile: turnover state=%q note_set=%v, want scheduled and no note", afterState, afterNote != nil)
	}
}

func i64str(n int64) string { return strconv.FormatInt(n, 10) }
