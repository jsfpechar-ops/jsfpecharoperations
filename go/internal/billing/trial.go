package billing

import (
	"strings"
	"time"
)

// trialDateLayout is the format of billing_account.trial_started_at and
// trial_ends_at: a Prague calendar date, as billingjob writes them.
const trialDateLayout = "2006-01-02"

func trialZone() *time.Location {
	if loc, err := time.LoadLocation("Europe/Prague"); err == nil {
		return loc
	}
	return time.UTC
}

func calendarDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// TrialExpired reports whether a trialing account is past its trial. trial_ends_at
// is the last Prague day of the trial; billingjob ends it the day after. A missing
// or unparseable end counts as expired, so the PMS gate fails closed.
func TrialExpired(status, trialEndsAt string, now time.Time) bool {
	if status != "trialing" {
		return false
	}
	end, err := time.Parse(trialDateLayout, first10(strings.TrimSpace(trialEndsAt)))
	if err != nil {
		return true
	}
	return calendarDay(now.In(trialZone())).After(end)
}

// ResolveCapabilitiesAt is ResolveCapabilities with the trial window enforced:
// a trialing account past trial_ends_at loses PMS access.
func ResolveCapabilitiesAt(plan, status, trialEndsAt, email string, now time.Time, getenv func(string) string) Capabilities {
	if TrialExpired(status, trialEndsAt, now) {
		return Capabilities{}
	}
	return ResolveCapabilities(plan, status, email, getenv)
}
