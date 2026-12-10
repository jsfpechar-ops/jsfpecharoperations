package properties

import (
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// hostHasPMS reports whether the host's plan unlocks the Channels page, so
// property screens only offer the link when /apartments/{id}/channels exists.
func hostHasPMS(host *session.Host, now time.Time, getenv func(string) string) bool {
	var plan, status, trialEndsAt string
	if b := host.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	return billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, host.Workspace.Username, now, getenv).HasPMS
}
