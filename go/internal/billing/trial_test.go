package billing

import (
	"testing"
	"time"
)

func pmsOn(key string) string {
	if key == "UBYHOST_PMS_ENABLED" {
		return "1"
	}
	return ""
}

func TestResolveCapabilitiesAtFailsClosed(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	future := now.AddDate(0, 0, UltraTrialDays).Format(time.RFC3339)
	past := now.Add(-time.Second).Format(time.RFC3339)
	cases := []struct {
		name, plan, status, end string
		want                    bool
	}{
		{"trialing ultra inside window", "ultra", "trialing", future, true},
		{"trialing ultra expired", "ultra", "trialing", past, false},
		{"trialing ultra without end", "ultra", "trialing", "", false},
		{"active ultra", "ultra", "active", "", true},
		{"canceled ultra", "ultra", "canceled", future, false},
		{"paused ultra", "ultra", "paused", future, false},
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

func TestUltraTrialWindowIsFourteenDays(t *testing.T) {
	start := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, UltraTrialDays)
	if TrialExpired("trialing", end.Add(-time.Second).Format(time.RFC3339), start) {
		t.Fatal("trial expired one second before day 14")
	}
	if !TrialExpired("trialing", end.Format(time.RFC3339), end) {
		t.Fatal("trial still open at day 14")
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
