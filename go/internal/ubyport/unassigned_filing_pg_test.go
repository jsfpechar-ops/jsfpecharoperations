package ubyport

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// TestUnassignedPooledStayBlockedFromCollectionAndClaimPG covers Round-2 P1 Blocker #2:
// (1) an otherwise eligible foreign guest on an unassigned pooled stay is NEVER
//
//	collected by CollectSendable and NEVER claimed by ClaimSendable,
//
// (2) an assignment change between collection and claim invalidates the stale
//
//	payload in ClaimSendable, and
//
// (3) after physical unit assignment, CollectSendable + ClaimSendable proceed
//
//	cleanly under the assigned unit (and its IDUB).
func TestUnassignedPooledStayBlockedFromCollectionAndClaimPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 14, 30, 0, 0, time.UTC)

	var ownerID, apt1, apt2, resID, guestID int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('uby-pool@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_idub, uby_ws_user, uby_ws_password_enc, automation_mode, submit_after_hours, active, permalink_token, created_at)
		VALUES ($1, 'Placeholder Unit 1', 'IDUB-UNIT-1', 'u1', 'p1', 'automatic', 0, 1, 'tok-u1', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, uby_idub, uby_ws_user, uby_ws_password_enc, automation_mode, submit_after_hours, active, permalink_token, created_at)
		VALUES ($1, 'Physical Unit 2', 'IDUB-UNIT-2', 'u2', 'p2', 'automatic', 0, 1, 'tok-u2', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt2)

	resUpd := "2026-06-01T10:00:00Z"
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, status, unit_assignment_state, registration_completed_at, created_at, updated_at)
		VALUES ($1, 'channex', 'pooled-unassigned-1', '2026-06-01', '2026-06-05', 'active', 'unassigned', $2, $2, $2) RETURNING id`,
		apt1, resUpd).Scan(&resID)
	_ = pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, filled_at, created_at, updated_at)
		VALUES ($1, '2026-06-01T14:00:00Z', '2026-06-01T14:00:00Z', '2026-06-01T14:00:00Z') RETURNING id`, resID).Scan(&guestID)
	gCols := collectValidGuest(t)
	gCols["stay_from"] = "2026-06-01"
	gCols["stay_to"] = "2026-06-05"
	gCols["updated_at"] = resUpd
	collectSet(t, pool, "guest", guestID, gCols)

	dec, _ := collectDecrypter(t)

	// 1. Unassigned stay MUST produce ZERO sendable pairs from CollectSendable!
	pairs, err := CollectSendable(ctx, pool, apt1, CollectOptions{
		Decrypt: dec, IgnoreAutomation: true, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 0 {
		t.Fatalf("CollectSendable collected %d guests for an unassigned pooled stay, want 0", len(pairs))
	}

	// 2. ClaimSendable MUST ALSO refuse to claim an unassigned stay directly!
	_, kept, err := ClaimSendable(ctx, pool, []ClaimPair{{
		GuestID: guestID, SubmitState: "pending",
		Built: &ClaimBuilt{
			StayFrom: "2026-06-01", StayTo: "2026-06-05", GuestUpdated: resUpd,
			DateFrom: "2026-06-01", DateTo: "2026-06-05", ResUpdated: resUpd,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 0 {
		t.Fatalf("ClaimSendable claimed %d guests for an unassigned stay, want 0", len(kept))
	}

	// 3. Assign physically to Unit 2 (IDUB-UNIT-2) -> Unit 1 stays 0, Unit 2 collects the guest
	//    and builds the payload under Unit 2's IDUB; if assignment changes between collection
	//    and claim, ClaimSendable drops the stale payload!
	assignedAt := "2026-06-01T14:15:00.123456Z"
	if _, err := pool.Exec(ctx, `UPDATE reservation SET apartment_id = $2, unit_assignment_state = 'assigned', assigned_unit_at = $3, updated_at = $3 WHERE id = $1`,
		resID, apt2, assignedAt); err != nil {
		t.Fatal(err)
	}
	pairsU1, err := CollectSendable(ctx, pool, apt1, CollectOptions{Decrypt: dec, IgnoreAutomation: true, Now: func() time.Time { return now }})
	if err != nil || len(pairsU1) != 0 {
		t.Fatalf("placeholder Unit 1 still collected %d guests after assignment to Unit 2 (err=%v)", len(pairsU1), err)
	}
	pairsU2, err := CollectSendable(ctx, pool, apt2, CollectOptions{Decrypt: dec, IgnoreAutomation: true, Now: func() time.Time { return now }})
	if err != nil || len(pairsU2) != 1 {
		t.Fatalf("assigned Unit 2 CollectSendable = %d (err=%v), want 1", len(pairsU2), err)
	}
	var assignedIDUB string
	if err := pool.QueryRow(ctx, `SELECT a.uby_idub FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1`, resID).Scan(&assignedIDUB); err != nil || assignedIDUB != "IDUB-UNIT-2" {
		t.Fatalf("assigned reservation IDUB = %q (err=%v), want IDUB-UNIT-2", assignedIDUB, err)
	}

	// Simulate stay changing back to unassigned between collection and claim -> ClaimSendable MUST drop it!
	if _, err := pool.Exec(ctx, `UPDATE reservation SET unit_assignment_state = 'unassigned' WHERE id = $1`, resID); err != nil {
		t.Fatal(err)
	}
	built := pairsU2[0].Built
	submitState := "pending"
	if pairsU2[0].Outcome.SubmitState != nil {
		submitState = *pairsU2[0].Outcome.SubmitState
	}
	_, keptStale, err := ClaimSendable(ctx, pool, []ClaimPair{{GuestID: guestID, SubmitState: submitState, Built: &built}})
	if err != nil || len(keptStale) != 0 {
		t.Fatalf("ClaimSendable accepted guest after unit became unassigned: kept=%d err=%v", len(keptStale), err)
	}

	// Restore assigned on Unit 2 -> ClaimSendable claims cleanly under Unit 2!
	if _, err := pool.Exec(ctx, `UPDATE reservation SET unit_assignment_state = 'assigned' WHERE id = $1`, resID); err != nil {
		t.Fatal(err)
	}
	tok, keptOK, err := ClaimSendable(ctx, pool, []ClaimPair{{GuestID: guestID, SubmitState: submitState, Built: &built}})
	if err != nil || len(keptOK) != 1 {
		t.Fatalf("ClaimSendable on assigned Unit 2 failed: kept=%d err=%v", len(keptOK), err)
	}
	_ = ReleaseSendableClaim(ctx, pool, tok)
}
