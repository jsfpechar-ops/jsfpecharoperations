package billing

import (
	"testing"
	"time"
)

func trialEnv(vals map[string]string) func(string) string {
	return func(key string) string { return vals[key] }
}

var pmsOn = trialEnv(map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"})

func TestResolveCapabilitiesAtFailsClosed(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name, plan, status, end string
		want                    bool
	}{
		{"trialing ultra inside window", "ultra", "trialing", "2026-12-23", true},
		{"trialing ultra on its last day", "ultra", "trialing", "2026-12-09", true},
		{"trialing ultra expired yesterday", "ultra", "trialing", "2026-12-08", false},
		{"trialing ultra without end", "ultra", "trialing", "", false},
		{"active ultra", "ultra", "active", "", true},
		{"canceled ultra", "ultra", "canceled", "2026-12-23", false},
		{"paused ultra", "ultra", "paused", "2026-12-23", false},
		{"active standard keeps no PMS", "standard", "active", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveCapabilitiesAt(tc.plan, tc.status, tc.end, "host@example.test", now, pmsOn).HasPMS
			if got != tc.want {
				t.Fatalf("HasPMS = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTrialExpiredFollowsPragueLastDay(t *testing.T) {
	end := "2026-12-09"
	if TrialExpired("trialing", end, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("trial expired on its last Prague day")
	}
	if !TrialExpired("trialing", end, time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("trial still open the day after its last Prague day")
	}
}

func TestTrialExpiredIgnoresNonTrialing(t *testing.T) {
	now := time.Now()
	for _, status := range []string{"active", "canceling", "canceled", "paused"} {
		if TrialExpired(status, "", now) {
			t.Fatalf("status %q treated as trial expiry", status)
		}
	}
}
