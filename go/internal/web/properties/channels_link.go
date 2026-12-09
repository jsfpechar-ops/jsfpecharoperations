package properties

import (
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// hostHasPMS reports whether the host's plan unlocks the Channels page, so
// property screens only offer the link when /apartments/{id}/channels exists.
func hostHasPMS(host *session.Host, getenv func(string) string) bool {
	var plan, status string
	if b := host.WorkspaceBilling; b != nil && b.Loaded {
		plan, status = b.Plan, b.Status
	}
	return billing.ResolveCapabilities(plan, status, host.Workspace.Username, getenv).HasPMS
}
