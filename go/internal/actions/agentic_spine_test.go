package actions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestFromUbyPortCodeT1DuplicateAndFieldErrors(t *testing.T) {
	// T1: code 150 on a record UbyHost already sent is success (nil error).
	if err := FromUbyPortCode("ERR_CZE_150", true); err != nil {
		t.Fatalf("T1: code 150 sent by UbyHost must be treated as already filed, got %v", err)
	}
	// Code 150 not sent by UbyHost must raise host-fixable duplicate error.
	if err := FromUbyPortCode("150", false); err == nil || err.Code != ErrUbyPortDuplicate || err.Fixer != "host" {
		t.Fatalf("unsent 150 must return ErrUbyPortDuplicate, got %+v", err)
	}
	// Code 112 (late but accepted) is not an error.
	if err := FromUbyPortCode("112", false); err != nil {
		t.Fatalf("112 late accepted must return nil, got %v", err)
	}
	// Code 106 is guest-fixable field rejection.
	if err := FromUbyPortCode("106", false); err == nil || err.Code != ErrUbyPortRejected || err.Fixer != "guest" {
		t.Fatalf("106 expected guest-fixable rejection, got %+v", err)
	}
	if err := FromUbyPortTransportError("auth"); err.Code != ErrUbyPortAuth || err.Fixer != "host" {
		t.Fatalf("auth transport error mismatch: %+v", err)
	}
}

func TestRunIdempotentReplaysPerOwnerAndKey(t *testing.T) {
	store := NewMemoryIdempotencyStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	actorA := Actor{Type: ActorMCP, OwnerUserID: 1, GrantID: "grant-1"}
	actorB := Actor{Type: ActorMCP, OwnerUserID: 2, GrantID: "grant-2"}

	calls := 0
	fn := func(_ context.Context) (int, error) {
		calls++
		return calls * 100, nil
	}

	v1, rep1, err := RunIdempotent(context.Background(), store, actorA, "create_stay", "req-abc", time.Hour, now, fn)
	if err != nil || rep1 || v1 != 100 {
		t.Fatalf("first call unexpected: v=%d rep=%v err=%v", v1, rep1, err)
	}
	v2, rep2, err := RunIdempotent(context.Background(), store, actorA, "create_stay", "req-abc", time.Hour, now.Add(time.Minute), fn)
	if err != nil || !rep2 || v2 != 100 || calls != 1 {
		t.Fatalf("replay failed: v=%d rep=%v calls=%d err=%v", v2, rep2, calls, err)
	}
	// Different owner with same key must NOT receive Owner A's cached result (tenant isolation).
	v3, rep3, err := RunIdempotent(context.Background(), store, actorB, "create_stay", "req-abc", time.Hour, now.Add(time.Minute), fn)
	if err != nil || rep3 || v3 != 200 || calls != 2 {
		t.Fatalf("cross-tenant isolation failed: v=%d rep=%v calls=%d err=%v", v3, rep3, calls, err)
	}
}

type failingCompleteStore struct {
	*MemoryIdempotencyStore
}

func (f failingCompleteStore) Complete(_ context.Context, _ int64, _, _ string, _ []byte, _ time.Time) error {
	return errors.New("outbox write failed")
}

func TestRunIdempotentConcurrentCallersExecuteOnce(t *testing.T) {
	store := NewMemoryIdempotencyStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	actor := Actor{Type: ActorHavel, OwnerUserID: 7}
	if _, _, err := store.Acquire(context.Background(), actor, "create_stay", "key-live", now, now.Add(time.Minute), now.Add(time.Hour)); err != nil {
		t.Fatalf("seed reservation: %v", err)
	}
	var calls atomic.Int32
	fn := func(_ context.Context) (int, error) {
		calls.Add(1)
		return 1, nil
	}
	_, rep, err := RunIdempotent(context.Background(), store, actor, "create_stay", "key-live", time.Hour, now, fn)
	if !errors.Is(err, ErrIdempotencyInProgress) || rep || calls.Load() != 0 {
		t.Fatalf("live lease must block execution: rep=%v calls=%d err=%v", rep, calls.Load(), err)
	}
}

func TestRunIdempotentCompleteErrorIsReturned(t *testing.T) {
	store := failingCompleteStore{NewMemoryIdempotencyStore()}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	actor := Actor{Type: ActorHavel, OwnerUserID: 7}
	_, _, err := RunIdempotent(context.Background(), store, actor, "create_stay", "key-complete", time.Hour, now,
		func(_ context.Context) (int, error) { return 5, nil })
	if err == nil || err.Error() != "outbox write failed" {
		t.Fatalf("complete error must propagate, got %v", err)
	}
}

func TestRunIdempotentFailedFnReleasesReservation(t *testing.T) {
	store := NewMemoryIdempotencyStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	actor := Actor{Type: ActorHavel, OwnerUserID: 7}
	calls := 0
	fn := func(_ context.Context) (int, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("boom")
		}
		return 42, nil
	}
	if _, _, err := RunIdempotent(context.Background(), store, actor, "create_stay", "key-retry", time.Hour, now, fn); err == nil {
		t.Fatal("first call must return fn error")
	}
	v, rep, err := RunIdempotent(context.Background(), store, actor, "create_stay", "key-retry", time.Hour, now.Add(time.Second), fn)
	if err != nil || rep || v != 42 || calls != 2 {
		t.Fatalf("retry after failure must re-execute: v=%d rep=%v calls=%d err=%v", v, rep, calls, err)
	}
}

func TestMemoryIdempotencyIsolatesLargeOwnerIDs(t *testing.T) {
	store := NewMemoryIdempotencyStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ownerA := Actor{Type: ActorHavel, OwnerUserID: 1114112}
	ownerB := Actor{Type: ActorHavel, OwnerUserID: 1114113}
	if _, _, err := RunIdempotent(context.Background(), store, ownerA, "create_stay", "same", time.Hour, now,
		func(_ context.Context) (int, error) { return 100, nil }); err != nil {
		t.Fatalf("owner A: %v", err)
	}
	v, rep, err := RunIdempotent(context.Background(), store, ownerB, "create_stay", "same", time.Hour, now,
		func(_ context.Context) (int, error) { return 200, nil })
	if err != nil || rep || v != 200 {
		t.Fatalf("owner B must not replay owner A: v=%d rep=%v err=%v", v, rep, err)
	}
}

func TestUbyPortAndStayFeeFilingTargets(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	u := UbyPortTarget{}

	clean := u.EvaluateCleanStay(StayFilingSnapshot{
		ReservationID:        10,
		PropertyName:         "Vinohrady 3",
		DateFrom:             "2026-12-01",
		RegisteredGuests:     2,
		ReportableForeigners: 2,
		CompleteReportable:   2,
		CredentialsReady:     true,
	}, now)
	if !clean.ReadyToAutoFile || clean.Status != "ready" || len(clean.Blockers) != 0 {
		t.Fatalf("expected clean stay ready to auto-file, got %+v", clean)
	}
	if clean.StatutoryDeadline == "" || clean.HardAutoCap == "" {
		t.Fatalf("missing deadline computation: %+v", clean)
	}

	blocked := u.EvaluateCleanStay(StayFilingSnapshot{
		ReservationID:        11,
		PropertyName:         "Karlin 1",
		DateFrom:             "2026-12-01",
		RegisteredGuests:     2,
		ReportableForeigners: 2,
		CompleteReportable:   1,
		CredentialsReady:     false,
		OpenCriticalAlerts:   1,
	}, now)
	if blocked.ReadyToAutoFile || blocked.Status != "blocked" || len(blocked.Blockers) != 3 {
		t.Fatalf("expected 3 blockers, got %+v", blocked)
	}

	czechOnly := u.EvaluateCleanStay(StayFilingSnapshot{
		ReservationID:        12,
		DateFrom:             "2026-12-01",
		RegisteredGuests:     2,
		ReportableForeigners: 0,
	}, now)
	if czechOnly.Status != "not_required" {
		t.Fatalf("expected not_required for domestic-only stay, got %+v", czechOnly)
	}

	sf := StayFeeTarget{}
	sfBlocked := sf.EvaluateCleanStay(StayFilingSnapshot{ReservationID: 12, DateFrom: "2026-12-01", StayFeeRateCZK: 0}, now)
	if sfBlocked.ReadyToAutoFile || sfBlocked.Status != "blocked" {
		t.Fatalf("stay fee with zero rate must block: %+v", sfBlocked)
	}
	sfOK := sf.EvaluateCleanStay(StayFilingSnapshot{ReservationID: 12, DateFrom: "2026-12-01", StayFeeRateCZK: 50}, now)
	if !sfOK.ReadyToAutoFile || sfOK.Status != "ready" {
		t.Fatalf("stay fee with rate must be ready: %+v", sfOK)
	}
}

func TestNewSixDigitPINAndExtendedActors(t *testing.T) {
	for i := 0; i < 20; i++ {
		pin, err := NewSixDigitPIN()
		if err != nil || len(pin) != 6 {
			t.Fatalf("expected 6-digit PIN, got %q err=%v", pin, err)
		}
	}
	for _, aType := range []string{ActorHost, ActorHavel, ActorLeon, ActorMCP, ActorAutopilot, ActorGuest, ActorSystem, ActorAPIKey, ActorTeamMember} {
		if err := ValidateExtendedActor(Actor{Type: aType, OwnerUserID: 5}); err != nil {
			t.Errorf("valid actor %q rejected: %v", aType, err)
		}
	}
	if err := ValidateExtendedActor(Actor{Type: ActorMCP, OwnerUserID: 0}); err == nil {
		t.Fatal("zero owner_user_id must be rejected")
	}
}
