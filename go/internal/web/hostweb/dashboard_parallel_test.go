package hostweb

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunBoundedConcurrencyAndCancel(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var ran atomic.Int32

	fns := make([]func(context.Context) error, 8)
	for i := range fns {
		fns[i] = func(ctx context.Context) error {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			inFlight.Add(-1)
			ran.Add(1)
			return nil
		}
	}

	if err := runBounded(context.Background(), 3, fns...); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ran.Load() != 8 {
		t.Fatalf("expected 8 tasks to run, got %d", ran.Load())
	}
	if maxInFlight.Load() > 3 {
		t.Fatalf("exceeded concurrency limit 3: max=%d", maxInFlight.Load())
	}

	sentinel := errors.New("boom")
	err := runBounded(context.Background(), 2,
		func(context.Context) error { return sentinel },
		func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
}

func TestApplyOnboardingState(t *testing.T) {
	var out DashboardData
	apts := []dashApartment{{
		row:         apartmentRow{ID: 42, Name: "Flat A", Active: true, Feeds: 1},
		addrHouseNo: "10",
		addrZip:     "11000",
		addrObec:    "Praha",
	}}
	obs := onboardingStats{entityCount: 1, readyEntities: 1, manualStays: 0, dismissed: "0"}
	applyOnboardingState(7, apts, 1, obs, &out)

	if !out.Onboarding.WizardComplete {
		t.Fatalf("expected WizardComplete=true")
	}
	if out.SetupBanner {
		t.Fatalf("expected SetupBanner=false when wizard is complete")
	}
	if out.Onboarding.Completed != 3 {
		t.Fatalf("expected 3 completed steps (entity, property, calendars), got %d", out.Onboarding.Completed)
	}

	var out2 DashboardData
	aptsIncomplete := []dashApartment{{row: apartmentRow{ID: 43, Name: "Flat B"}}}
	applyOnboardingState(7, aptsIncomplete, 0, onboardingStats{dismissed: "1"}, &out2)
	if out2.Onboarding.WizardComplete {
		t.Fatalf("expected WizardComplete=false")
	}
	if out2.SetupBanner {
		t.Fatalf("expected SetupBanner=false when dismissed=1")
	}
}
