package pms

import "time"

type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

const (
	sameDayBookingWindow    = 12 * time.Hour
	unregisteredArrivalFrom = 4 * time.Hour
	arrivalGracePastWindow  = 24 * time.Hour
)

const (
	ReasonSameDaySingleNight     = "same_day_single_night"
	ReasonGuestCountMismatch     = "guest_count_mismatch"
	ReasonPartyOrHostilityFlag   = "party_or_hostility_flag"
	ReasonUnregisteredNearArrive = "unregistered_near_arrival"
)

// StayRiskInput carries only counts, timestamps and classifier booleans. It holds no guest text or PII.
type StayRiskInput struct {
	Now                  time.Time
	BookedAt             time.Time
	CheckInAt            time.Time
	Nights               int
	RegisteredGuests     int
	ApartmentMaxGuests   int
	PartyOrHostilityFlag bool
}

type StayRiskResult struct {
	Level       RiskLevel
	HoldAutoPIN bool
	Reasons     []string
}

// EvaluateStayRisk scores a stay before arrival. A zero ApartmentMaxGuests disables the guest-count check.
func EvaluateStayRisk(in StayRiskInput) StayRiskResult {
	reasons := make([]string, 0, 4)
	mediumSignals := 0
	high := false

	if in.Nights == 1 && !in.BookedAt.IsZero() && !in.CheckInAt.IsZero() {
		lead := in.CheckInAt.Sub(in.BookedAt)
		if lead <= sameDayBookingWindow && lead >= -arrivalGracePastWindow {
			reasons = append(reasons, ReasonSameDaySingleNight)
			mediumSignals++
		}
	}
	if in.ApartmentMaxGuests > 0 && in.RegisteredGuests > in.ApartmentMaxGuests {
		reasons = append(reasons, ReasonGuestCountMismatch)
		high = true
	}
	if in.PartyOrHostilityFlag {
		reasons = append(reasons, ReasonPartyOrHostilityFlag)
		high = true
	}
	if in.RegisteredGuests == 0 && !in.Now.IsZero() && !in.CheckInAt.IsZero() {
		untilCheckIn := in.CheckInAt.Sub(in.Now)
		if untilCheckIn <= unregisteredArrivalFrom && untilCheckIn >= -arrivalGracePastWindow {
			reasons = append(reasons, ReasonUnregisteredNearArrive)
			mediumSignals++
		}
	}

	level := RiskLow
	switch {
	case high || mediumSignals >= 2:
		level = RiskHigh
	case mediumSignals == 1:
		level = RiskMedium
	}
	return StayRiskResult{Level: level, HoldAutoPIN: level == RiskHigh, Reasons: reasons}
}
