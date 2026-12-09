package billing

import (
	"testing"
	"time"
)

func trialEnv(vals map[string]string) func(string) string {
	return func(key string) string { return vals[key] }
}

var pmsOn = trialEnv(map[string]string{"UBYHOST_PMS_ENABLED": "1"})

var ultraPublicOn = trialEnv(map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"})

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

func TestUltraTrialWindowIsFourteenDays(t *testing.T) {
	start := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	gotStart, end := UltraTrialWindow(start)
	if gotStart != "2026-12-09" || end != "2026-12-23" {
		t.Fatalf("window = %s..%s, want 2026-12-09..2026-12-23", gotStart, end)
	}
	if TrialExpired("trialing", end, start.AddDate(0, 0, UltraTrialDays)) {
		t.Fatal("trial expired on its last day")
	}
	if !TrialExpired("trialing", end, start.AddDate(0, 0, UltraTrialDays+1)) {
		t.Fatal("trial still open the day after its last day")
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

func TestUltraTrialOffered(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	acc := func(plan, status string) *BillingAccount {
		return &BillingAccount{Plan: plan, Status: status, TrialEndsAt: "2026-12-23"}
	}
	pilot := trialEnv(map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1",
		"UBYHOST_PMS_EMAILS": "host@example.test"})
	cases := []struct {
		name   string
		acc    *BillingAccount
		getenv func(string) string
		want   bool
	}{
		{"core active offered", acc("standard", "active"), ultraPublicOn, true},
		{"core trialing offered", acc("standard", "trialing"), ultraPublicOn, true},
		{"already ultra not offered", acc("ultra", "active"), ultraPublicOn, false},
		{"canceled not offered", acc("standard", "canceled"), ultraPublicOn, false},
		{"no account not offered", nil, ultraPublicOn, false},
		{"public flag off not offered", acc("standard", "active"), pmsOn, false},
		{"pms flag off not offered", acc("standard", "active"),
			trialEnv(map[string]string{"UBYHOST_ULTRA_PUBLIC": "1"}), false},
		{"pilot host already has PMS not offered", acc("standard", "active"), pilot, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UltraTrialOffered(tc.acc, "host@example.test", now, tc.getenv); got != tc.want {
				t.Fatalf("UltraTrialOffered = %v, want %v", got, tc.want)
			}
		})
	}
}
