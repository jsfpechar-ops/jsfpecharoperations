package ubyport

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

func TestRefreshRegistrationCompletedAtHostImmediate(t *testing.T) {
	const recent = "2026-11-01T11:00:00+00:00" // 1 hour before recoverNow (not 12h quiet)
	pool := claimTestPool(t)
	ctx := context.Background()

	// Complete stay (declared=2, filed=2, recently touched):
	// guest-side RefreshRegistrationCompletedAt waits for explicit confirm / 12h quiet,
	// while host-side RefreshRegistrationCompletedAtHost stamps immediately.
	res := refreshFixture(t, pool, 2, 2, 0, recent, nil)

	guestGot, err := RefreshRegistrationCompletedAt(ctx, pool, res, nil, recoverNow)
	if err != nil {
		t.Fatal(err)
	}
	if guestGot != nil {
		t.Fatalf("guest RefreshRegistrationCompletedAt stamped %q, want nil before confirm/12h", *guestGot)
	}

	hostGot, err := RefreshRegistrationCompletedAtHost(ctx, pool, res, nil, recoverNow)
	if err != nil {
		t.Fatal(err)
	}
	if hostGot == nil || *hostGot == "" {
		t.Fatalf("host RefreshRegistrationCompletedAtHost returned %v, want immediate stamp", hostGot)
	}
	col := storeRead(t, pool, "reservation", res, "registration_completed_at")["registration_completed_at"]
	if col != *hostGot {
		t.Fatalf("reservation.registration_completed_at = %q, want %q", col, *hostGot)
	}
}

func TestSubmitCompletedStayHostStampsAndFilesImmediately(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC) }
	pool := claimTestPool(t)
	ctx := context.Background()
	env := completionEnv()
	ref := completionFixtureApartment(t, pool, env, "immediate")

	// Fresh stay (registration_completed_at = NULL, guest touched 1h ago, declared=1).
	resID, _ := completionAddStay(t, pool, ref.ID,
		map[string]any{
			"declared_guests":           1,
			"registration_completed_at": nil,
		},
		map[string]any{
			"surname":    "HostEntered",
			"created_at": "2026-11-01T15:00:00+00:00",
			"updated_at": "2026-11-01T15:00:00+00:00",
		})

	var calls int
	opts := &SubmitCompletedStayOptions{
		Submit: func(_ context.Context, _ SweepDeps, aptID int64, o CollectOptions, mode string) ([]BatchResult, error) {
			calls++
			if aptID != ref.ID || mode != "completion_immediate" || len(o.OnlyGuestIDs) != 1 {
				t.Errorf("unexpected submit args apt=%d mode=%q guests=%v", aptID, mode, o.OnlyGuestIDs)
			}
			return nil, nil
		},
	}

	called, err := SubmitCompletedStayHost(ctx, pool, env, now, ref.ID, resID, opts)
	if err != nil || !called {
		t.Fatalf("SubmitCompletedStayHost = (%v, %v), want (true, nil)", called, err)
	}
	if calls != 1 {
		t.Fatalf("submit calls = %d, want 1", calls)
	}
	col := storeRead(t, pool, "reservation", resID, "registration_completed_at")["registration_completed_at"]
	if col == "<nil>" || col == "" {
		t.Fatal("registration_completed_at was not stamped by SubmitCompletedStayHost")
	}
}

func TestSubmitCompletedStayGuestWaitsHostStampsImmediately(t *testing.T) {
	const recent = "2026-11-01T11:00:00+00:00"
	pool := claimTestPool(t)
	ctx := context.Background()
	env := completionEnv()
	res := refreshFixture(t, pool, 2, 2, 0, recent, nil)
	var aptID int64
	if err := pool.QueryRow(ctx, `SELECT apartment_id FROM reservation WHERE id = $1`, res).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	keys, err := secure.LoadDataKeys(env)
	if err != nil {
		t.Fatal(err)
	}
	pwEnc, err := keys.EncryptString("fixture-pw-2075")
	if err != nil {
		t.Fatal(err)
	}
	collectSet(t, pool, "apartment", aptID, map[string]any{
		"automation_mode":     "immediate",
		"uby_ws_password_enc": pwEnc,
	})
	now := func() time.Time { return time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC) }

	var guestCalls, hostCalls int
	opts := func(counter *int) *SubmitCompletedStayOptions {
		return &SubmitCompletedStayOptions{
			Submit: func(_ context.Context, _ SweepDeps, aptID int64, o CollectOptions, mode string) ([]BatchResult, error) {
				*counter++
				return nil, nil
			},
		}
	}

	guestCalled, err := SubmitCompletedStay(ctx, pool, env, now, aptID, res, opts(&guestCalls))
	if err != nil {
		t.Fatal(err)
	}
	if guestCalled || guestCalls != 0 {
		t.Fatalf("guest SubmitCompletedStay = (%v, calls=%d), want (false, 0) before confirm/quiet", guestCalled, guestCalls)
	}
	if col := storeRead(t, pool, "reservation", res, "registration_completed_at")["registration_completed_at"]; col != "<nil>" {
		t.Fatalf("guest path stamped registration_completed_at = %q, want nil", col)
	}

	hostCalled, err := SubmitCompletedStayHost(ctx, pool, env, now, aptID, res, opts(&hostCalls))
	if err != nil || !hostCalled || hostCalls != 1 {
		t.Fatalf("host SubmitCompletedStayHost = (%v, calls=%d, err=%v), want (true, 1, nil)", hostCalled, hostCalls, err)
	}
	if col := storeRead(t, pool, "reservation", res, "registration_completed_at")["registration_completed_at"]; col == "<nil>" || col == "" {
		t.Fatal("host path did not stamp registration_completed_at")
	}
}
