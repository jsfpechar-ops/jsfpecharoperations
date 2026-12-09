package billing

import (
	"strings"
	"time"
)

// UltraTrialDays is the length of the in-place Core-to-Ultra trial.
const UltraTrialDays = 14

// TrialExpired reports whether a trialing account has passed its trial end.
// A missing or unparseable end counts as expired, so the PMS gate fails closed.
func TrialExpired(status, trialEndsAt string, now time.Time) bool {
	if status != "trialing" {
		return false
	}
	end, err := time.Parse(time.RFC3339, strings.TrimSpace(trialEndsAt))
	if err != nil {
		return true
	}
	return !now.Before(end)
}

// ResolveCapabilitiesAt is ResolveCapabilities with the trial window enforced:
// a trialing account past trial_ends_at loses PMS access.
func ResolveCapabilitiesAt(plan, status, trialEndsAt, email string, now time.Time, getenv func(string) string) Capabilities {
	if TrialExpired(status, trialEndsAt, now) {
		return Capabilities{}
	}
	return ResolveCapabilities(plan, status, email, getenv)
}
