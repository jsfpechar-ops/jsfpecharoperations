package actions

import (
	"context"
	"strings"
	"testing"
)

func TestRegenerateGuestPINDryRunAndOwnerScoping(t *testing.T) {
	pool := actionsTestPool(t)
	actionsSeedOwnersAndStays(t, pool)
	ctx := context.Background()
	owner := Actor{Type: ActorHavel, OwnerUserID: 1, ActorUsername: "host-a"}
	other := Actor{Type: ActorHavel, OwnerUserID: 2, ActorUsername: "host-b"}

	dry, err := RegenerateGuestPIN(ctx, pool, owner, 11, true)
	if err != nil || !dry.DryRun {
		t.Fatalf("dry-run: %+v err=%v", dry, err)
	}
	var pinBefore string
	if err := pool.QueryRow(ctx, `SELECT permalink_pin FROM apartment WHERE id = 11`).Scan(&pinBefore); err != nil {
		t.Fatal(err)
	}
	if pinBefore != "111111" {
		t.Fatalf("dry-run mutated PIN: %q", pinBefore)
	}

	live, err := RegenerateGuestPIN(ctx, pool, owner, 11, false)
	if err != nil || live.DryRun || live.Data.PIN == "" {
		t.Fatalf("live regenerate: %+v err=%v", live, err)
	}
	if len(live.Data.PIN) != 6 || strings.Trim(live.Data.PIN, "0123456789") != "" {
		t.Fatalf("PIN %q is not six digits", live.Data.PIN)
	}
	var pinAfter, otherPIN string
	if err := pool.QueryRow(ctx, `SELECT permalink_pin FROM apartment WHERE id = 11`).Scan(&pinAfter); err != nil {
		t.Fatal(err)
	}
	if pinAfter != live.Data.PIN || pinAfter == pinBefore {
		t.Fatalf("stored PIN %q != returned %q (was %q)", pinAfter, live.Data.PIN, pinBefore)
	}
	if err := pool.QueryRow(ctx, `SELECT permalink_pin FROM apartment WHERE id = 12`).Scan(&otherPIN); err != nil {
		t.Fatal(err)
	}
	if otherPIN != "222222" {
		t.Fatalf("other owner PIN changed to %q", otherPIN)
	}

	_, err = RegenerateGuestPIN(ctx, pool, owner, 12, false)
	if err == nil {
		t.Fatal("must not regenerate another owner's apartment")
	}
	if ae, ok := AsActionError(err); !ok || ae.Code != ErrNotFound {
		t.Fatalf("foreign regenerate: %+v", err)
	}
	_, err = RegenerateGuestPIN(ctx, pool, other, 11, false)
	if err == nil {
		t.Fatal("owner B must not rotate owner A PIN")
	}
}

func TestCancelStayDryRunAndOwnerScoping(t *testing.T) {
	pool := actionsTestPool(t)
	actionsSeedOwnersAndStays(t, pool)
	ctx := context.Background()
	owner := Actor{Type: ActorMCP, OwnerUserID: 1, GrantID: "grant-test"}

	preview, err := CancelStay(ctx, pool, owner, 101, true)
	if err != nil || !preview.DryRun || preview.Data.Status != "cancelled" {
		t.Fatalf("dry-run cancel: %+v err=%v", preview, err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM reservation WHERE id = 101`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "confirmed" {
		t.Fatalf("dry-run cancelled stay: status=%q", status)
	}

	done, err := CancelStay(ctx, pool, owner, 101, false)
	if err != nil || done.DryRun || done.Data.Status != "cancelled" {
		t.Fatalf("live cancel: %+v err=%v", done, err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM reservation WHERE id = 101`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("expected cancelled, got %q", status)
	}

	_, err = CancelStay(ctx, pool, owner, 102, false)
	if err == nil {
		t.Fatal("must not cancel another owner's stay")
	}
	if ae, ok := AsActionError(err); !ok || ae.Code != ErrNotFound {
		t.Fatalf("foreign cancel: %+v", err)
	}
}

func TestCancelStayLocksGuestClaim(t *testing.T) {
	pool := actionsTestPool(t)
	actionsSeedOwnersAndStays(t, pool)
	ctx := context.Background()
	owner := Actor{Type: ActorMCP, OwnerUserID: 1, GrantID: "grant-test"}

	if _, err := pool.Exec(ctx,
		`INSERT INTO reservation_claim (reservation_id, state, token_hash, token_version, created_at, updated_at)
		 VALUES (101, 'provisional', 'live-token-hash', 1, '2026-01-01', '2026-01-01')`); err != nil {
		t.Fatal(err)
	}

	preview, err := CancelStay(ctx, pool, owner, 101, true)
	if err != nil || !preview.DryRun {
		t.Fatalf("dry-run cancel: %+v err=%v", preview, err)
	}
	var tokenHash, lockedAt string
	if err := pool.QueryRow(ctx,
		`SELECT COALESCE(token_hash, ''), COALESCE(guest_access_locked_at, '')
		 FROM reservation_claim WHERE reservation_id = 101`).Scan(&tokenHash, &lockedAt); err != nil {
		t.Fatal(err)
	}
	if tokenHash != "live-token-hash" || lockedAt != "" {
		t.Fatalf("dry-run locked claim: hash=%q locked=%q", tokenHash, lockedAt)
	}

	done, err := CancelStay(ctx, pool, owner, 101, false)
	if err != nil || done.DryRun {
		t.Fatalf("live cancel: %+v err=%v", done, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT COALESCE(token_hash, ''), COALESCE(guest_access_locked_at, '')
		 FROM reservation_claim WHERE reservation_id = 101`).Scan(&tokenHash, &lockedAt); err != nil {
		t.Fatal(err)
	}
	if tokenHash != "" {
		t.Fatalf("token_hash still %q after cancel", tokenHash)
	}
	if lockedAt == "" {
		t.Fatal("guest_access_locked_at empty after cancel")
	}
}

func TestUpdateStayDryRunLeavesRowUnchanged(t *testing.T) {
	pool := actionsTestPool(t)
	actionsSeedOwnersAndStays(t, pool)
	ctx := context.Background()
	owner := Actor{Type: ActorHost, OwnerUserID: 1, ActorUsername: "host-a"}
	note := "Late train"
	count := 3

	res, err := UpdateStay(ctx, pool, owner, UpdateStayInput{
		ReservationID: 101,
		DateFrom:      "2026-12-06",
		GuestCount:    &count,
		Note:          &note,
	}, true)
	if err != nil || !res.DryRun {
		t.Fatalf("dry-run update: %+v err=%v", res, err)
	}
	var dateFrom string
	var guests int
	if err := pool.QueryRow(ctx, `SELECT date_from, COALESCE(expected_guests_override, 0) FROM reservation WHERE id = 101`).Scan(&dateFrom, &guests); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2026-12-05" || guests != 0 {
		t.Fatalf("dry-run wrote stay: from=%q guests=%d", dateFrom, guests)
	}

	live, err := UpdateStay(ctx, pool, owner, UpdateStayInput{ReservationID: 101, DateFrom: "2026-12-06", GuestCount: &count}, false)
	if err != nil || live.DryRun {
		t.Fatalf("live update: %+v err=%v", live, err)
	}
	if err := pool.QueryRow(ctx, `SELECT date_from, expected_guests_override FROM reservation WHERE id = 101`).Scan(&dateFrom, &guests); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2026-12-06" || guests != 3 {
		t.Fatalf("live update failed: from=%q guests=%d", dateFrom, guests)
	}
}

func TestResolveAlertOwnerScoping(t *testing.T) {
	pool := actionsTestPool(t)
	actionsSeedOwnersAndStays(t, pool)
	ctx := context.Background()
	_, err := pool.Exec(ctx,
		`INSERT INTO alert (id, owner_user_id, level, kind, message, created_at, user_dismissed) VALUES
		 (501, 1, 'warning', 'deadline', 'Deadline warning', '2026-12-01', 0),
		 (502, 2, 'critical', 'deadline', 'Deadline critical', '2026-12-01', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	ownerA := Actor{Type: ActorHost, OwnerUserID: 1, ActorUsername: "host-a"}
	ownerB := Actor{Type: ActorHost, OwnerUserID: 2, ActorUsername: "host-b"}

	preview, err := ResolveAlert(ctx, pool, ownerA, 501, true)
	if err != nil || !preview.DryRun {
		t.Fatalf("dry-run resolve: %+v err=%v", preview, err)
	}
	var dismissed int
	if err := pool.QueryRow(ctx, `SELECT user_dismissed FROM alert WHERE id = 501`).Scan(&dismissed); err != nil {
		t.Fatal(err)
	}
	if dismissed != 0 {
		t.Fatal("dry-run dismissed alert")
	}

	_, err = ResolveAlert(ctx, pool, ownerA, 502, false)
	if err == nil {
		t.Fatal("owner A must not dismiss owner B alert")
	}
	if ae, ok := AsActionError(err); !ok || ae.Code != ErrNotFound {
		t.Fatalf("cross-owner resolve: %+v", err)
	}

	live, err := ResolveAlert(ctx, pool, ownerA, 501, false)
	if err != nil || live.DryRun {
		t.Fatalf("live resolve: %+v err=%v", live, err)
	}
	if err := pool.QueryRow(ctx, `SELECT user_dismissed FROM alert WHERE id = 501`).Scan(&dismissed); err != nil {
		t.Fatal(err)
	}
	if dismissed != 1 {
		t.Fatalf("alert 501 dismissed=%d", dismissed)
	}

	// Owner B's alert untouched.
	if err := pool.QueryRow(ctx, `SELECT user_dismissed FROM alert WHERE id = 502`).Scan(&dismissed); err != nil {
		t.Fatal(err)
	}
	if dismissed != 0 {
		t.Fatal("owner B alert must stay active")
	}
	_, _ = ResolveAlert(ctx, pool, ownerB, 502, false)
}
