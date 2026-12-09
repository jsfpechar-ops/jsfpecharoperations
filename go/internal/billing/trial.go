package billing

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// UltraTrialDays is the length of the in-place Core-to-Ultra trial.
const UltraTrialDays = 14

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

// UltraTrialWindow returns the Prague start and end dates of an Ultra trial begun
// at now, in the billing_account format. The end follows billingjob's trial rule.
func UltraTrialWindow(now time.Time) (start, end string) {
	zone := trialZone()
	return calendarDay(now.In(zone)).Format(trialDateLayout),
		calendarDay(now.UTC().AddDate(0, 0, UltraTrialDays).In(zone)).Format(trialDateLayout)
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

// UltraTrialOffered reports whether the account may start the in-place Ultra trial:
// the PMS and public Ultra flags are on, the account is active or trialing and not
// already Ultra, and it has no PMS access today.
func UltraTrialOffered(acc *BillingAccount, username string, now time.Time, getenv func(string) string) bool {
	if acc == nil || !PMSEnabled(getenv) || !UltraPublicEnabled(getenv) {
		return false
	}
	if acc.Plan == "ultra" || (acc.Status != "active" && acc.Status != "trialing") {
		return false
	}
	return !ResolveCapabilitiesAt(acc.Plan, acc.Status, acc.TrialEndsAt, username, now, getenv).HasPMS
}

// StartUltraTrial moves the owner's account onto plan ultra in trialing status for
// UltraTrialDays. It updates only billing_account, so apartments, stays, UbyPort
// credentials and TTLock locks are untouched. It reports false when the account is
// missing, already Ultra, or neither active nor trialing.
func StartUltraTrial(ctx context.Context, pool *pgxpool.Pool, owner int64, now time.Time) (bool, error) {
	start, end := UltraTrialWindow(now)
	tag, err := pool.Exec(ctx, `UPDATE billing_account
		SET plan = 'ultra', status = 'trialing', trial_started_at = $1, trial_ends_at = $2, updated_at = $3
		WHERE owner_user_id = $4 AND plan IS DISTINCT FROM 'ultra' AND status IN ('active', 'trialing')`,
		start, end, ubyport.UTCNow(), owner)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := audit(ctx, pool, HostActor, "billing_trial", "ultra_started", owner); err != nil {
		return true, err
	}
	return true, nil
}
