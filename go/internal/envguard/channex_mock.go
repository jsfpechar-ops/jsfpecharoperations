package envguard

import (
	"fmt"
	"strings"
)

// ValidateChannexMock refuses to start when UBYHOST_CHANNEX_MODE=mock is set outside
// staging or local, or alongside a live UbyPort endpoint. The mock serves fabricated
// OTA data, so a production host must never see it.
func ValidateChannexMock(getenv func(string) string) error {
	if !channexMockRequested(getenv) {
		return nil
	}
	deploy := deployment(getenv)
	uby := ubyportEnv(getenv)
	if deploy != "staging" && deploy != "local" || uby == "prod" {
		return fmt.Errorf(
			"UBYHOST_CHANNEX_MODE=mock serves fabricated Channex data and is only for staging; "+
				"remove it when UBYHOST_DEPLOYMENT=%s or UBYHOST_UBYPORT_ENV=%s",
			deploy, uby,
		)
	}
	return nil
}

// ChannexMockActive reports whether the in-memory Channex mock replaces the real client.
// It is false whenever ValidateChannexMock refuses the configuration.
func ChannexMockActive(getenv func(string) string) bool {
	return channexMockRequested(getenv) && ValidateChannexMock(getenv) == nil
}

func channexMockRequested(getenv func(string) string) bool {
	return strings.EqualFold(strings.TrimSpace(getenv("UBYHOST_CHANNEX_MODE")), "mock")
}
