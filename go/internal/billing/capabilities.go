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
// UltraEnabled is the dark-launch gate: with it off nobody gets PMS features,
// not even Ultra accounts or pilot emails. When it is on, active/trialing/
// canceling Ultra accounts and allowlisted pilot emails (UBYHOST_PMS_EMAILS)
// receive PMS access.
func ResolveCapabilities(plan, status, email string, getenv func(string) string) Capabilities {
	if !UltraEnabled(getenv) {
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

// UltraEnabled is the one dark-launch gate for UbyHost Ultra. It is off unless
// UBYHOST_ULTRA_ENABLED=1, and it also needs UBYHOST_PMS_ENABLED=1, because
// Ultra sells PMS service and must never be offered without the runtime behind
// it. Every Ultra surface (plan card, order, capabilities, public page, nav,
// routes) checks this function and nothing else.
func UltraEnabled(getenv func(string) string) bool {
	return strings.TrimSpace(getenv("UBYHOST_ULTRA_ENABLED")) == "1" && PMSEnabled(getenv)
}

// UltraPublicEnabled reports whether the public /ultra marketing page and the
// /cenik cross-link are open: UltraEnabled plus UBYHOST_ULTRA_PUBLIC=1.
func UltraPublicEnabled(getenv func(string) string) bool {
	return UltraEnabled(getenv) && strings.TrimSpace(getenv("UBYHOST_ULTRA_PUBLIC")) == "1"
}

// EligiblePlans returns the plans that a workspace may select in checkout or
// switch to via plan change. Standard and Max are always eligible so existing
// Ultra customers can always downgrade or manage their account. Ultra needs
// UltraEnabled plus either UBYHOST_ULTRA_PUBLIC=1 (open sale), pilot allowlist
// membership, or an existing Ultra plan.
func EligiblePlans(acc *BillingAccount, username string, getenv func(string) string) []string {
	openSale := strings.TrimSpace(getenv("UBYHOST_ULTRA_PUBLIC")) == "1"
	ultraOK := UltraEnabled(getenv) && (openSale ||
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
