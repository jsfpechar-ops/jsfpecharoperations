package trustladder

import (
	"testing"
	"time"
)

func TestEvaluateL3Autopilot(t *testing.T) {
	cases := []struct {
		name         string
		input        L3Input
		wantAction   string
		wantReason   string
		wantLevel    Level
		wantEscalate bool
	}{
		{
			name:       "clean accepted stay proceeds on L3",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true},
			wantAction: ActionProceedAutopilot, wantReason: ReasonAccepted, wantLevel: L3,
		},
		{
			name:       "L3 without standing instruction fails closed",
			input:      L3Input{Level: L3},
			wantAction: ActionRequireApproval, wantReason: ReasonStandingInstructionMissing, wantLevel: LevelSupervised,
		},
		{
			name:       "standing instruction on a non-L3 level fails closed",
			input:      L3Input{Level: LevelSupervised, StandingInstructionAccepted: true},
			wantAction: ActionRequireApproval, wantReason: ReasonLevelBelowL3, wantLevel: LevelSupervised,
		},
		{
			name:       "manual level fails closed",
			input:      L3Input{Level: LevelManual, StandingInstructionAccepted: true},
			wantAction: ActionRequireApproval, wantReason: ReasonLevelBelowL3, wantLevel: LevelSupervised,
		},
		{
			name:       "duplicate 150 is marked filed idempotently",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, ResponseCode: "150"},
			wantAction: ActionMarkAlreadyFiled, wantReason: ReasonDuplicate150, wantLevel: L3,
		},
		{
			name:       "duplicate 150 with zero padding and prefix",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, ResponseCode: "ERR_CZE_0150"},
			wantAction: ActionMarkAlreadyFiled, wantReason: ReasonDuplicate150, wantLevel: L3,
		},
		{
			name:       "duplicate 150 does not depend on failure kind",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, ResponseCode: "150", Failure: FailureTransient, Attempt: 1},
			wantAction: ActionMarkAlreadyFiled, wantReason: ReasonDuplicate150, wantLevel: L3,
		},
		{
			name:       "auth error pauses autopilot",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureAuth},
			wantAction: ActionPauseAutopilot, wantReason: ReasonAutopilotPaused, wantLevel: LevelSupervised, wantEscalate: true,
		},
		{
			name:       "xml validation error pauses autopilot",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureXMLValidation},
			wantAction: ActionPauseAutopilot, wantReason: ReasonAutopilotPaused, wantLevel: LevelSupervised, wantEscalate: true,
		},
		{
			name:       "transient error retries with backoff while attempts remain",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureTransient, Attempt: 1, MaxAttempts: 3},
			wantAction: ActionRetryBackoff, wantReason: ReasonTransientRetry, wantLevel: L3,
		},
		{
			name:       "transient error pauses after max attempts",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureTransient, Attempt: 3, MaxAttempts: 3},
			wantAction: ActionPauseAutopilot, wantReason: ReasonTransientExhausted, wantLevel: LevelSupervised, wantEscalate: true,
		},
		{
			name:       "transient error uses default max attempts when unset",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureTransient, Attempt: 3},
			wantAction: ActionPauseAutopilot, wantReason: ReasonTransientExhausted, wantLevel: LevelSupervised, wantEscalate: true,
		},
		{
			name:       "unknown failure kind fails closed",
			input:      L3Input{Level: L3, StandingInstructionAccepted: true, Failure: FailureKind("mystery")},
			wantAction: ActionPauseAutopilot, wantReason: ReasonUnknownFailure, wantLevel: LevelSupervised, wantEscalate: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateL3Autopilot(tc.input)
			if got.Action != tc.wantAction {
				t.Errorf("Action = %q, want %q", got.Action, tc.wantAction)
			}
			if got.Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", got.Reason, tc.wantReason)
			}
			if got.EffectiveLevel != tc.wantLevel {
				t.Errorf("EffectiveLevel = %q, want %q", got.EffectiveLevel, tc.wantLevel)
			}
			if got.Escalate != tc.wantEscalate {
				t.Errorf("Escalate = %v, want %v", got.Escalate, tc.wantEscalate)
			}
		})
	}
}

func TestEvaluateL3AutopilotRetryBackoff(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 30 * time.Second},
		{2, 60 * time.Second},
		{3, 120 * time.Second},
		{4, 240 * time.Second},
		{5, 480 * time.Second},
		{6, 10 * time.Minute},
		{20, 10 * time.Minute},
	}
	for _, tc := range cases {
		got := EvaluateL3Autopilot(L3Input{
			Level:                       L3,
			StandingInstructionAccepted: true,
			Failure:                     FailureTransient,
			Attempt:                     tc.attempt,
			MaxAttempts:                 100,
		})
		if got.Action != ActionRetryBackoff {
			t.Fatalf("attempt %d: Action = %q, want %q", tc.attempt, got.Action, ActionRetryBackoff)
		}
		if got.RetryAfter != tc.want {
			t.Errorf("attempt %d: RetryAfter = %v, want %v", tc.attempt, got.RetryAfter, tc.want)
		}
	}
}

func TestEvaluateL3AutopilotNeverRetriesDuplicateOrAuth(t *testing.T) {
	inputs := []L3Input{
		{Level: L3, StandingInstructionAccepted: true, ResponseCode: "150", Failure: FailureAuth},
		{Level: L3, StandingInstructionAccepted: true, Failure: FailureAuth, Attempt: 0, MaxAttempts: 10},
	}
	for _, in := range inputs {
		got := EvaluateL3Autopilot(in)
		if got.Action == ActionRetryBackoff {
			t.Errorf("input %+v: retried, want no retry", in)
		}
	}
}
