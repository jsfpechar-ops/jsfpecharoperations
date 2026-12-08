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
// UBYHOST_PMS_ENABLED=0 switches everything off. Otherwise an active or
// trialing Ultra account gets the features, and so does a pilot account whose
// email is listed in UBYHOST_PMS_EMAILS, whatever its plan. Every other
// billing status fails closed.
func ResolveCapabilities(plan, status, email string, getenv func(string) string) Capabilities {
	flag := strings.TrimSpace(getenv("UBYHOST_PMS_ENABLED"))
	if flag == "0" {
		return Capabilities{}
	}
	if status != "active" && status != "trialing" && status != "canceling" {
		return Capabilities{}
	}
	if plan != "ultra" && !inPilotList(email, getenv("UBYHOST_PMS_EMAILS")) {
		return Capabilities{}
	}
	if flag != "1" && !inPilotList(email, getenv("UBYHOST_PMS_EMAILS")) {
		return Capabilities{}
	}
	return Capabilities{HasPMS: true, HasInbox: true, HasARI: true, HasReviews: true}
}

// PMSEnabled reports whether the PMS feature flag is explicitly on.
func PMSEnabled(getenv func(string) string) bool {
	return strings.TrimSpace(getenv("UBYHOST_PMS_ENABLED")) == "1"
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
