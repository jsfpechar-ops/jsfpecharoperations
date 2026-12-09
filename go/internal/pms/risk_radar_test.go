package pms

import (
	"slices"
	"testing"
	"time"
)

func TestEvaluateStayRisk(t *testing.T) {
	checkIn := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	farBooked := checkIn.Add(-14 * 24 * time.Hour)
	base := StayRiskInput{
		Now:                checkIn.Add(-48 * time.Hour),
		BookedAt:           farBooked,
		CheckInAt:          checkIn,
		Nights:             3,
		RegisteredGuests:   2,
		ApartmentMaxGuests: 4,
	}
	with := func(f func(*StayRiskInput)) StayRiskInput {
		in := base
		f(&in)
		return in
	}

	tests := []struct {
		name    string
		in      StayRiskInput
		level   RiskLevel
		hold    bool
		reasons []string
	}{
		{
			name:  "no signals is low",
			in:    base,
			level: RiskLow,
		},
		{
			name: "same day single night alone is medium",
			in: with(func(in *StayRiskInput) {
				in.Nights = 1
				in.BookedAt = checkIn.Add(-6 * time.Hour)
			}),
			level:   RiskMedium,
			reasons: []string{ReasonSameDaySingleNight},
		},
		{
			name: "single night booked 13h before check-in is not same day",
			in: with(func(in *StayRiskInput) {
				in.Nights = 1
				in.BookedAt = checkIn.Add(-13 * time.Hour)
			}),
			level: RiskLow,
		},
		{
			name: "same day booking with two nights is not a single night",
			in: with(func(in *StayRiskInput) {
				in.Nights = 2
				in.BookedAt = checkIn.Add(-1 * time.Hour)
			}),
			level: RiskLow,
		},
		{
			name: "no registered guests within 4h of arrival is medium",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 0
				in.Now = checkIn.Add(-3 * time.Hour)
			}),
			level:   RiskMedium,
			reasons: []string{ReasonUnregisteredNearArrive},
		},
		{
			name: "no registered guests more than 4h before arrival is low",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 0
				in.Now = checkIn.Add(-5 * time.Hour)
			}),
			level: RiskLow,
		},
		{
			name: "two medium signals escalate to high and hold auto PIN",
			in: with(func(in *StayRiskInput) {
				in.Nights = 1
				in.BookedAt = checkIn.Add(-1 * time.Hour)
				in.RegisteredGuests = 0
				in.Now = checkIn.Add(-1 * time.Hour)
			}),
			level:   RiskHigh,
			hold:    true,
			reasons: []string{ReasonSameDaySingleNight, ReasonUnregisteredNearArrive},
		},
		{
			name: "guest count above capacity is high",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 5
			}),
			level:   RiskHigh,
			hold:    true,
			reasons: []string{ReasonGuestCountMismatch},
		},
		{
			name: "guest count equal to capacity is low",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 4
			}),
			level: RiskLow,
		},
		{
			name: "zero capacity disables the guest count check",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 9
				in.ApartmentMaxGuests = 0
			}),
			level: RiskLow,
		},
		{
			name: "party or hostility flag is high",
			in: with(func(in *StayRiskInput) {
				in.PartyOrHostilityFlag = true
			}),
			level:   RiskHigh,
			hold:    true,
			reasons: []string{ReasonPartyOrHostilityFlag},
		},
		{
			name: "flag combined with a medium signal lists every reason in order",
			in: with(func(in *StayRiskInput) {
				in.PartyOrHostilityFlag = true
				in.Nights = 1
				in.BookedAt = checkIn.Add(-2 * time.Hour)
			}),
			level:   RiskHigh,
			hold:    true,
			reasons: []string{ReasonSameDaySingleNight, ReasonPartyOrHostilityFlag},
		},
		{
			name: "zero timestamps do not falsely trigger time-window signals",
			in: StayRiskInput{
				Nights:             1,
				RegisteredGuests:   0,
				ApartmentMaxGuests: 4,
			},
			level:   RiskLow,
			hold:    false,
			reasons: nil,
		},
		{
			name: "historical stay days past check-in does not trigger unregistered_near_arrival",
			in: with(func(in *StayRiskInput) {
				in.RegisteredGuests = 0
				in.Now = checkIn.Add(72 * time.Hour)
			}),
			level:   RiskLow,
			hold:    false,
			reasons: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateStayRisk(tc.in)
			if got.Level != tc.level {
				t.Fatalf("level = %q, want %q", got.Level, tc.level)
			}
			if got.HoldAutoPIN != tc.hold {
				t.Fatalf("HoldAutoPIN = %v, want %v", got.HoldAutoPIN, tc.hold)
			}
			if !slices.Equal(got.Reasons, tc.reasons) {
				t.Fatalf("reasons = %v, want %v", got.Reasons, tc.reasons)
			}
		})
	}
}
