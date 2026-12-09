package ai

type CheckInStatus string

const (
	CheckInComplete CheckInStatus = "complete"
	CheckInPartial  CheckInStatus = "partial"
	CheckInPending  CheckInStatus = "pending"
)

const (
	CleanerStateReady         = "ready"
	CleanerStateCleanReady    = "clean_ready"
	CleanerStateIssueReported = "issue_reported"
	DefaultOrphanExtensionGap = 2
)

type DecisionReason string

const (
	ReasonDisabled        DecisionReason = "disabled"
	ReasonCleanerIssue    DecisionReason = "cleaner_issue"
	ReasonSameDayTurnover DecisionReason = "same_day_turnover"
	ReasonNotReady        DecisionReason = "not_ready"
	ReasonSameDayCheckin  DecisionReason = "same_day_checkin"
	ReasonNoFreeNight     DecisionReason = "no_free_night"
	ReasonGapTooLong      DecisionReason = "gap_too_long"
)

type CheckInStatusResult struct {
	Status     CheckInStatus
	Registered int
	Expected   int
}

func EvaluateCheckInStatus(registered, expected int) CheckInStatusResult {
	registered = max(registered, 0)
	expected = max(expected, 0)
	res := CheckInStatusResult{Registered: registered, Expected: expected}
	switch {
	case registered == 0:
		res.Status = CheckInPending
	case registered >= expected:
		res.Status = CheckInComplete
	default:
		res.Status = CheckInPartial
	}
	return res
}

type EarlyCheckInDecision struct {
	Allowed bool
	Reason  DecisionReason
}

func EvaluateEarlyCheckIn(hasSameDayCheckout bool, cleanerState string, hostAllows bool) EarlyCheckInDecision {
	deny := func(reason DecisionReason) EarlyCheckInDecision {
		return EarlyCheckInDecision{Reason: reason}
	}
	switch {
	case !hostAllows:
		return deny(ReasonDisabled)
	case cleanerState == CleanerStateIssueReported:
		return deny(ReasonCleanerIssue)
	case !hasSameDayCheckout:
		return EarlyCheckInDecision{Allowed: true}
	case cleanerState == CleanerStateReady || cleanerState == CleanerStateCleanReady:
		return EarlyCheckInDecision{Allowed: true}
	case cleanerState == "" || cleanerState == "none":
		return deny(ReasonSameDayTurnover)
	default:
		return deny(ReasonNotReady)
	}
}

type LateCheckoutDecision struct {
	Allowed bool
	Reason  DecisionReason
}

func EvaluateLateCheckout(hasSameDayCheckin bool, hostAllows bool) LateCheckoutDecision {
	switch {
	case !hostAllows:
		return LateCheckoutDecision{Reason: ReasonDisabled}
	case hasSameDayCheckin:
		return LateCheckoutDecision{Reason: ReasonSameDayCheckin}
	default:
		return LateCheckoutDecision{Allowed: true}
	}
}

type ExtensionDecision struct {
	Eligible bool
	Reason   DecisionReason
}

func EvaluateOrphanExtension(freeAdjacentNights int, maxGap int) ExtensionDecision {
	if maxGap <= 0 {
		maxGap = DefaultOrphanExtensionGap
	}
	switch {
	case freeAdjacentNights < 1:
		return ExtensionDecision{Reason: ReasonNoFreeNight}
	case freeAdjacentNights > maxGap:
		return ExtensionDecision{Reason: ReasonGapTooLong}
	default:
		return ExtensionDecision{Eligible: true}
	}
}
