package team

import (
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
)

// workspaceHasPMS reports whether a workspace's billing grants PMS at the given
// instant. An expired trial fails closed.
func workspaceHasPMS(plan, status, trialEndsAt, username string, at time.Time, getenv func(string) string) bool {
	return billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, username, at, getenv).HasPMS
}
