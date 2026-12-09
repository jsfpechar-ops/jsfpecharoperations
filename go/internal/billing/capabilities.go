package billing

import "strings"

// Capabilities says which PMS-backed features an account may use. Standard and
// Max accounts get none of them; the zero value is the fail-closed answer.
type Capabilities struct {
	HasPMS     bool
	HasInbox   bool
	HasARI     bool
	HasReviews bool
}

// ResolveCapabilities maps a plan, billing status and host email to features.
// UBYHOST_PMS_ENABLED=1 is ALWAYS required so host UI, webhooks, and workers
// never split-brain. When enabled, active/trialing/canceling Ultra accounts
// and allowlisted pilot emails (UBYHOST_PMS_EMAILS) receive PMS access.
func ResolveCapabilities(plan, status, email string, getenv func(string) string) Capabilities {
	if !PMSEnabled(getenv) {
		return Capabilities{}
	}
	if status != "active" && status != "trialing" && status != "canceling" {
		return Capabilities{}
	}
	if plan != "ultra" && !inPilotList(email, getenv("UBYHOST_PMS_EMAILS")) {
		return Capabilities{}
	}
	return Capabilities{HasPMS: true, HasInbox: true, HasARI: true, HasReviews: true}
}

// PMSEnabled reports whether the PMS runtime (UI, webhooks, worker) is explicitly on.
func PMSEnabled(getenv func(string) string) bool {
	return strings.TrimSpace(getenv("UBYHOST_PMS_ENABLED")) == "1"
}

// UltraPublicEnabled reports whether the public /ultra marketing page and
// /cenik cross-link are open. Off by default during gated pilot.
func UltraPublicEnabled(getenv func(string) string) bool {
	return strings.TrimSpace(getenv("UBYHOST_ULTRA_PUBLIC")) == "1"
}

// EligiblePlans returns the plans that a workspace may select in checkout or
// switch to via plan change. Standard and Max are always eligible so existing
// Ultra customers can always downgrade or manage their account. Ultra requires
// UBYHOST_PMS_ENABLED=1 (so checkout never sells unavailable PMS service) plus
// either UBYHOST_ULTRA_PUBLIC=1, pilot allowlist membership, or an existing
// Ultra plan.
func EligiblePlans(acc *BillingAccount, username string, getenv func(string) string) []string {
	ultraOK := PMSEnabled(getenv) && (UltraPublicEnabled(getenv) ||
		inPilotList(username, getenv("UBYHOST_PMS_EMAILS")) ||
		(acc != nil && acc.Plan == "ultra"))
	if ultraOK {
		return []string{"standard", "max", "ultra"}
	}
	return []string{"standard", "max"}
}

// PlanEligible reports whether plan is in EligiblePlans for the given workspace.
func PlanEligible(plan string, acc *BillingAccount, username string, getenv func(string) string) bool {
	for _, p := range EligiblePlans(acc, username, getenv) {
		if p == plan {
			return true
		}
	}
	return false
}

func inPilotList(email, list string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	for _, item := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == email {
			return true
		}
	}
	return false
}
