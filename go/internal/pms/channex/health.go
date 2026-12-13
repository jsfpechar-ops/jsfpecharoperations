package channex

import (
	"errors"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
)

// ConnectionError is the stored property-map status for a channel whose Channex
// credentials were refused (401/403). The host must reconnect before sync resumes.
const ConnectionError = "error"

// ConnectionVerifying is the stored status after a reconnect until the first successful
// ARI push proves the credentials work. Pushes are allowed so that push can happen.
const ConnectionVerifying = "verifying"

// ConnectionHealth is the channel connection state read from one stored property map.
type ConnectionHealth struct {
	Mapped         bool
	ChatEnabled    bool
	NeedsReconnect bool
}

// HealthFromPropertyMap reads the connection state from the stored property map.
// An unmapped apartment has no connection to check.
func HealthFromPropertyMap(pm pms.PropertyMapRecord, mapped bool) ConnectionHealth {
	if !mapped {
		return ConnectionHealth{}
	}
	needs := pm.Status == ConnectionError || pm.Status == ConnectionVerifying
	return ConnectionHealth{Mapped: true, ChatEnabled: pm.ChatEnabled, NeedsReconnect: needs}
}

// ApplyProviderError returns the property map moved to the error status when Channex
// refused the credentials. It reports false when nothing changed, so the caller skips the write.
func ApplyProviderError(pm pms.PropertyMapRecord, err error, at time.Time) (pms.PropertyMapRecord, bool) {
	if !errors.Is(err, pms.ErrForbidden) || pm.Status == ConnectionError {
		return pm, false
	}
	if !statemachine.Allowed("pms_property_map.status", pm.Status, ConnectionError) {
		return pm, false
	}
	pm.Status = ConnectionError
	pm.LastError = "provider refused credentials"
	pm.UpdatedAt = at.UTC().Format(time.RFC3339)
	return pm, true
}
