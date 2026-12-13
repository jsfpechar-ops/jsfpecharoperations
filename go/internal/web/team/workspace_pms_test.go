package team

import (
	"testing"
	"time"
)

func TestWorkspaceHasPMSFailsClosedAfterTrial(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pmsOn := func(key string) string {
		if key == "UBYHOST_PMS_ENABLED" || key == "UBYHOST_ULTRA_ENABLED" {
			return "1"
		}
		return ""
	}
	cases := []struct {
		name, plan, status, trialEnds string
		want                          bool
	}{
		{"paid trialing inside window", "ultra", "trialing", "2026-12-23", true},
		{"paid trialing expired", "ultra", "trialing", "2026-12-09", false},
		{"paid trialing without end", "ultra", "trialing", "", false},
		{"paid active", "ultra", "active", "", true},
		{"standard active has no PMS", "standard", "active", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := workspaceHasPMS(tc.plan, tc.status, tc.trialEnds, "host@example.test", now, pmsOn); got != tc.want {
				t.Fatalf("workspaceHasPMS = %v, want %v", got, tc.want)
			}
		})
	}
}
