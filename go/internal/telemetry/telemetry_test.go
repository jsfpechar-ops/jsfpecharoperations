package telemetry

import "testing"

func TestSanitizeMetaBlocksPII(t *testing.T) {
	if _, err := SanitizeMeta(map[string]any{"passport_no": "P123"}); err == nil {
		t.Fatal("passport_no must be rejected from stay_event metadata")
	}
	if _, err := SanitizeMeta(map[string]any{"guest_email": "a@b.com"}); err == nil {
		t.Fatal("guest_email must be rejected from stay_event metadata")
	}
	raw, err := SanitizeMeta(map[string]any{"source": "ical", "nights": 3})
	if err != nil || raw == "" {
		t.Fatalf("safe metadata rejected: %v", err)
	}
}

func TestComputeZeroTouchMetrics(t *testing.T) {
	stays := []StayOutcome{
		{ReservationID: 1, FormComplete: true, DoorCodeIssued: true, Filed: true, Accepted: true},
		{ReservationID: 2, FormComplete: true, Filed: true, Accepted: true},
		{ReservationID: 3, FormComplete: true, Filed: true, Accepted: true, ManualHostActions: 1},
		{ReservationID: 4, FormComplete: true, Filed: true, Rejected: true, HadException: true},
	}
	sum := ComputeZeroTouch(stays, []float64{12, 40, 20}, 2, 30, "2026-11-01", "2026-12-01")
	if sum.TotalStays != 4 || sum.ZeroTouchStays != 2 || sum.ZeroTouchRatePct != 50.0 {
		t.Fatalf("unexpected zero-touch calc: %+v", sum)
	}
	if sum.RejectedFilings != 1 || sum.RejectedPer100 != 25.0 {
		t.Fatalf("unexpected rejection calc: %+v", sum)
	}
	if sum.MedianResolveMinutes != 20.0 || sum.OpenExceptions != 2 {
		t.Fatalf("unexpected exception stats: %+v", sum)
	}
}
