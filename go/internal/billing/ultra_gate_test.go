package billing

import (
	"reflect"
	"testing"
)

// The dark-launch gate: with UBYHOST_ULTRA_ENABLED unset or 0, no Ultra
// surface is open, whatever the other Ultra or PMS flags say.
func TestUltraGateDefaultsOff(t *testing.T) {
	everythingElse := map[string]string{
		"UBYHOST_PMS_ENABLED":  "1",
		"UBYHOST_ULTRA_PUBLIC": "1",
		"UBYHOST_PMS_EMAILS":   "pilot@example.com",
	}
	with := func(extra map[string]string) func(string) string {
		m := map[string]string{}
		for k, v := range everythingElse {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return envOf(m)
	}
	if UltraEnabled(envOf(nil)) {
		t.Fatal("UltraEnabled with an empty environment")
	}
	if UltraEnabled(with(nil)) {
		t.Fatal("UltraEnabled without UBYHOST_ULTRA_ENABLED, even with PMS and public flags on")
	}
	if UltraEnabled(with(map[string]string{"UBYHOST_ULTRA_ENABLED": "0"})) {
		t.Fatal("UltraEnabled with UBYHOST_ULTRA_ENABLED=0")
	}
	if UltraPublicEnabled(with(nil)) {
		t.Fatal("public /ultra page open without the gate")
	}
	if got := EligiblePlans(&BillingAccount{Plan: "ultra"}, "pilot@example.com", with(nil)); !reflect.DeepEqual(got, []string{"standard", "max"}) {
		t.Fatalf("eligible plans with the gate off = %v, want standard and max only", got)
	}
	if ResolveCapabilities("ultra", "active", "pilot@example.com", with(nil)) != (Capabilities{}) {
		t.Fatal("Ultra or pilot capabilities granted with the gate off")
	}
}

func TestUltraGateNeedsPMSRuntime(t *testing.T) {
	ultraOnly := envOf(map[string]string{"UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"})
	if UltraEnabled(ultraOnly) || UltraPublicEnabled(ultraOnly) {
		t.Fatal("Ultra opened with UBYHOST_PMS_ENABLED off: it would sell PMS service without the runtime")
	}
	if got := EligiblePlans(nil, "", ultraOnly); !reflect.DeepEqual(got, []string{"standard", "max"}) {
		t.Fatalf("eligible plans = %v, want standard and max", got)
	}
}

func TestUltraGateOpensWithBothFlags(t *testing.T) {
	both := envOf(map[string]string{"UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_PMS_ENABLED": "1"})
	if !UltraEnabled(both) {
		t.Fatal("UltraEnabled off with both flags on")
	}
	if UltraPublicEnabled(both) {
		t.Fatal("public page open without UBYHOST_ULTRA_PUBLIC")
	}
	if got := EligiblePlans(nil, "", both); !reflect.DeepEqual(got, []string{"standard", "max"}) {
		t.Fatalf("eligible plans without open sale or pilot = %v", got)
	}
	open := envOf(map[string]string{"UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"})
	if !UltraPublicEnabled(open) {
		t.Fatal("public page closed with the full gate open")
	}
	if got := EligiblePlans(nil, "", open); !reflect.DeepEqual(got, []string{"standard", "max", "ultra"}) {
		t.Fatalf("eligible plans with open sale = %v", got)
	}
}
