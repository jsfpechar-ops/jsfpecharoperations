package trustladder

import (
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// L3 is the autopilot level. The stored Level for L3 is LevelAutopilot; a
// fallback to LevelSupervised (L2) is the fail-closed level.
const L3 = LevelAutopilot

const (
	ActionProceedAutopilot = "proceed_autopilot"
	ActionMarkAlreadyFiled = "mark_already_filed"
	ActionRetryBackoff     = "retry_backoff"
	ActionPauseAutopilot   = "pause_autopilot"
	ActionRequireApproval  = "require_approval"

	ReasonStandingInstructionMissing = "standing_instruction_missing"
	ReasonLevelBelowL3               = "level_below_l3"
	ReasonAccepted                   = "accepted"
	ReasonDuplicate150               = "duplicate_150"
	ReasonAutopilotPaused            = "autopilot_paused"
	ReasonTransientRetry             = "transient_retry"
	ReasonTransientExhausted         = "transient_retries_exhausted"
	ReasonUnknownFailure             = "unknown_failure"

	defaultL3MaxAttempts = 3
	l3BackoffBase        = 30 * time.Second
	l3BackoffCap         = 10 * time.Minute
)

// FailureKind classifies a UbyPort failure for the L3 evaluator. The caller
// maps transport and fault errors onto these kinds; the zero value means none.
type FailureKind string

const (
	FailureNone          FailureKind = ""
	FailureAuth          FailureKind = "auth"
	FailureXMLValidation FailureKind = "xml_validation"
	FailureTransient     FailureKind = "transient"
)

// L3Input is the complete, PII-free input to EvaluateL3Autopilot.
type L3Input struct {
	Level                       Level
	StandingInstructionAccepted bool
	ResponseCode                string
	Failure                     FailureKind
	// Attempt counts failed attempts so far, including the one being evaluated.
	Attempt     int
	MaxAttempts int
}

// L3Decision tells the caller what the autopilot does next. EffectiveLevel is
// the level the stay runs at after this decision; Escalate asks for a host
// notification.
type L3Decision struct {
	Action         string        `json:"action"`
	Reason         string        `json:"reason"`
	EffectiveLevel Level         `json:"effective_level"`
	RetryAfter     time.Duration `json:"retry_after_ns,omitempty"`
	Escalate       bool          `json:"escalate"`
}

// EvaluateL3Autopilot is a deterministic, fail-closed decision for one UbyPort
// filing outcome. It never reads the database and never calls the network.
func EvaluateL3Autopilot(input L3Input) L3Decision {
	if input.Level != L3 {
		return L3Decision{Action: ActionRequireApproval, Reason: ReasonLevelBelowL3, EffectiveLevel: LevelSupervised}
	}
	if !input.StandingInstructionAccepted {
		return L3Decision{Action: ActionRequireApproval, Reason: ReasonStandingInstructionMissing, EffectiveLevel: LevelSupervised}
	}

	if ubyport.IsDuplicateCode(input.ResponseCode, nil) {
		return L3Decision{Action: ActionMarkAlreadyFiled, Reason: ReasonDuplicate150, EffectiveLevel: L3}
	}

	switch input.Failure {
	case FailureNone:
		return L3Decision{Action: ActionProceedAutopilot, Reason: ReasonAccepted, EffectiveLevel: L3}
	case FailureAuth, FailureXMLValidation:
		return pausedDecision()
	case FailureTransient:
		maxAttempts := input.MaxAttempts
		if maxAttempts <= 0 {
			maxAttempts = defaultL3MaxAttempts
		}
		if input.Attempt < maxAttempts {
			return L3Decision{
				Action:         ActionRetryBackoff,
				Reason:         ReasonTransientRetry,
				EffectiveLevel: L3,
				RetryAfter:     l3Backoff(input.Attempt),
			}
		}
		decision := pausedDecision()
		decision.Reason = ReasonTransientExhausted
		return decision
	default:
		decision := pausedDecision()
		decision.Reason = ReasonUnknownFailure
		return decision
	}
}

func pausedDecision() L3Decision {
	return L3Decision{
		Action:         ActionPauseAutopilot,
		Reason:         ReasonAutopilotPaused,
		EffectiveLevel: LevelSupervised,
		Escalate:       true,
	}
}

func l3Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := l3BackoffBase
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= l3BackoffCap {
			return l3BackoffCap
		}
	}
	return d
}
