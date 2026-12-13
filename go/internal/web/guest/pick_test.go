package guest

import (
	"context"
	"fmt"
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

func TestPartyStayGoneWhenUnassigned(t *testing.T) {
	if !(partyStay{status: "active", assignment: "unassigned"}).gone() {
		t.Fatal("unassigned stay must be gone from the guest party path")
	}
	if (partyStay{status: "active", assignment: "assigned"}).gone() {
		t.Fatal("assigned stay must stay open")
	}
	if (partyStay{status: "active"}).gone() {
		t.Fatal("legacy rows with empty assignment must stay open")
	}
}

func TestVisibleReservationsHidesUnassignedStay(t *testing.T) {
	pool := testPoolOptional(t)
	if pool == nil {
		return
	}
	ctx := t.Context()
	stamp := "2026-01-01T00:00:00Z"
	aptID := time.Now().UnixNano()%9000000000 + 5000000
	userID := aptID
	assignedID := aptID + 1
	unassignedID := aptID + 2
	mustExecGuest(t, ctx, pool, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES ($1, $2, 'x', 'host', 1, $3) ON CONFLICT DO NOTHING`, userID, fmt.Sprintf("u%d@example.test", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, city_en, active, permalink_token, permalink_pin, created_at)
		VALUES ($1, $2, 'Flat', 'Prague', 1, $3, '123456', $4)`, aptID, userID, fmt.Sprintf("tok%d", aptID), stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO reservation (id, apartment_id, uid, status, source, date_from, date_to, unit_assignment_state, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', 'ical', $4, $5, 'assigned', $6, $6)`,
		assignedID, aptID, fmt.Sprintf("stay-%d", assignedID), "2026-06-16", "2026-06-18", stamp)
	mustExecGuest(t, ctx, pool, `INSERT INTO reservation (id, apartment_id, uid, status, source, date_from, date_to, unit_assignment_state, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', 'ical', $4, $5, 'unassigned', $6, $6)`,
		unassignedID, aptID, fmt.Sprintf("stay-%d", unassignedID), "2026-06-16", "2026-06-19", stamp)

	apt := pickApartment{ID: aptID, WindowDays: 14, ReachbackDays: 365}
	today := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	got, err := visibleReservations(ctx, pool, apt, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != assignedID {
		t.Fatalf("visible=%v, want only assigned %d", got, assignedID)
	}

	extra, err := reservationForGuestExtra(ctx, pool, nil, nil, apt, unassignedID, today, got)
	if err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		t.Fatalf("unassigned stay leaked through extra lookup: %+v", extra)
	}

	stay, err := loadReservation(ctx, pool, unassignedID, aptID)
	if err != nil {
		t.Fatal(err)
	}
	if stay != nil {
		t.Fatalf("unassigned stay leaked through permalink load: %+v", stay)
	}
	stay, err = loadReservation(ctx, pool, assignedID, aptID)
	if err != nil || stay == nil || stay.id != assignedID {
		t.Fatalf("assigned stay missing from permalink load: %+v %v", stay, err)
	}
}
