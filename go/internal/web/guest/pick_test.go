package guest

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

func TestPickNightsLabelEnglish(t *testing.T) {
	got := pickNightsLabel("en", "2026-06-10", "2026-06-13")
	if got != "3 nights" {
		t.Fatalf("got %q", got)
	}
	got = pickNightsLabel("en", "2026-06-10", "2026-06-11")
	if got != "1 night" {
		t.Fatalf("one night %q", got)
	}
}

func TestPickNightsLabelCzech(t *testing.T) {
	got := pickNightsLabel("cs", "2026-06-10", "2026-06-12")
	if got != "2 noci" {
		t.Fatalf("got %q", got)
	}
}

func TestGuestPinRequiredEnv(t *testing.T) {
	getenv := func(k string) string {
		if k == "UBYHOST_GUEST_PIN" {
			return "no"
		}
		return ""
	}
	if guestPinRequired(getenv) {
		t.Fatal("expected off")
	}
}

func TestPragueTodayPickStable(t *testing.T) {
	if _, ok := validation.ParseISODate("2026-06-15"); !ok {
		t.Fatal("parse")
	}
}

func TestOwnedReservationIDsEmpty(t *testing.T) {
	ctx := context.Background()
	if got := ownedReservationIDs(ctx, nil, nil, map[int64]struct{}{1: {}}); got != nil {
		t.Fatalf("expected nil for empty resIDs, got %v", got)
	}
	if got := ownedReservationIDs(ctx, nil, []int64{10}, nil); got != nil {
		t.Fatalf("expected nil for empty owned, got %v", got)
	}
}

func TestReservationForGuestExtraReusesVisible(t *testing.T) {
	visible := []pickReservation{
		{ID: 77, DateFrom: "2026-06-10", DateTo: "2026-06-12"},
	}
	got, err := reservationForGuestExtra(context.Background(), nil, nil, nil, pickApartment{ID: 1}, 77, time.Now(), visible)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got == nil || got.ID != 77 || got.DateFrom != "2026-06-10" {
		t.Fatalf("got %+v, want ID 77 from visible slice", got)
	}
}
