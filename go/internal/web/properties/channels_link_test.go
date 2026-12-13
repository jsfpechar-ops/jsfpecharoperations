package properties

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestHostHasPMSFailsClosedAfterTrial(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pmsOn := func(key string) string {
		if key == "UBYHOST_PMS_ENABLED" || key == "UBYHOST_ULTRA_ENABLED" {
			return "1"
		}
		return ""
	}
	cases := []struct {
		name string
		b    *session.BillingInfo
		want bool
	}{
		{"no billing loaded", nil, false},
		{"not loaded", &session.BillingInfo{Plan: "ultra", Status: "active"}, false},
		{"paid trialing inside window", &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "trialing", TrialEndsAt: "2026-12-23"}, true},
		{"paid trialing expired", &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "trialing", TrialEndsAt: "2026-12-09"}, false},
		{"paid active", &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &session.Host{WorkspaceBilling: tc.b}
			if got := hostHasPMS(host, now, pmsOn); got != tc.want {
				t.Fatalf("hostHasPMS = %v, want %v", got, tc.want)
			}
		})
	}
}
