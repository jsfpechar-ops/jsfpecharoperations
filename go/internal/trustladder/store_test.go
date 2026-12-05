package trustladder

import (
	"context"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]Level{
		"manual":      LevelManual,
		"assisted":    LevelSupervised,
		"supervised":  LevelSupervised,
		"autopilot":   LevelAutopilot,
		"immediate":   LevelAutopilot,
		" Autopilot ": LevelAutopilot,
	}
	for raw, want := range cases {
		got, ok := ParseLevel(raw)
		if !ok || got != want {
			t.Fatalf("ParseLevel(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "auto", "scheduled", "<script>"} {
		if _, ok := ParseLevel(raw); ok {
			t.Fatalf("ParseLevel(%q) accepted an invalid level", raw)
		}
	}
}

func TestDisplayKey(t *testing.T) {
	cases := map[Level]string{
		LevelManual:     "manual",
		LevelSupervised: "assisted",
		LevelAutopilot:  "autopilot",
	}
	for lvl, want := range cases {
		if got := DisplayKey(lvl); got != want {
			t.Fatalf("DisplayKey(%q) = %q; want %q", lvl, got, want)
		}
	}
	for _, lvl := range []Level{"", "bogus"} {
		if got := DisplayKey(lvl); got != "manual" {
			t.Fatalf("DisplayKey(%q) = %q; want fail-safe manual", lvl, got)
		}
	}
}

func TestSettingKey(t *testing.T) {
	if got := SettingKey(42); got != "trust_level_apt_42" {
		t.Fatalf("SettingKey(42) = %q", got)
	}
}

func TestLoadPropertyLevelWithoutPool(t *testing.T) {
	lvl, err := LoadPropertyLevel(context.Background(), nil, 7)
	if err != nil || lvl != LevelSupervised {
		t.Fatalf("LoadPropertyLevel(nil pool) = %q, %v", lvl, err)
	}
}

func TestSavePropertyLevelRequiresPoolAndScope(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if err := SavePropertyLevel(ctx, nil, 1, 2, LevelManual, "host", now); err == nil {
		t.Fatal("expected error without pool")
	}
}

func TestCheckActionGate(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	clean := &actions.CleanCheckResult{ReadyToAutoFile: true}

	tests := []struct {
		name    string
		in      GateInput
		level   Level
		clean   *actions.CleanCheckResult
		allowed bool
		reason  string
	}{
		{"manual blocks unconfirmed tier1", GateInput{Tier: 1}, LevelManual, nil, false, "manual_level_requires_confirmation"},
		{"manual allows confirmed tier1", GateInput{Tier: 1, ExplicitConfirm: true}, LevelManual, nil, true, "confirmed_or_permitted"},
		{"autopilot allows tier1", GateInput{Tier: 1}, LevelAutopilot, nil, true, "confirmed_or_permitted"},
		{"autopilot tier2 needs confirm", GateInput{Tier: 2}, LevelAutopilot, nil, false, "tier_requires_confirmation"},
		{"supervised tier1 needs confirm", GateInput{Tier: 1}, LevelSupervised, nil, false, "tier_requires_confirmation"},
		{"irreversible needs confirmation", GateInput{Tier: 2, ActionType: "issue_invoice"}, LevelAutopilot, nil, false, "irreversible_requires_confirmation"},
		{"irreversible confirmed allowed", GateInput{Tier: 2, ActionType: "delete_stay", ExplicitConfirm: true}, LevelAutopilot, nil, true, "confirmed_or_permitted"},
		{"filing clean autopilot allowed", GateInput{Tier: 2, ActionType: "file_ubyport"}, LevelAutopilot, clean, true, "clean_stay_autopilot"},
		{"filing without clean check needs confirm", GateInput{Tier: 2, ActionType: "file_ubyport"}, LevelAutopilot, nil, false, "irreversible_requires_confirmation"},
		{"tier3 hard blocked", GateInput{Tier: 3, ExplicitConfirm: true}, LevelAutopilot, nil, false, "tier3_hard_blocked"},
		{"read only allowed", GateInput{Tier: 0}, LevelManual, nil, true, "read_only"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.Now = now
			got := gateWithLevel(in, tc.level, tc.clean)
			if got.Allowed != tc.allowed || got.Reason != tc.reason || got.Level != tc.level {
				t.Fatalf("got %+v; want allowed=%v reason=%q", got, tc.allowed, tc.reason)
			}
		})
	}

	res := CheckActionGate(ctx, nil, GateInput{Tier: 1, Now: now})
	if res.Allowed || res.Level != LevelManual || res.Decision != DecisionRequireApproval {
		t.Fatalf("unresolved apartment must fail safe to manual, got %+v", res)
	}
	res = CheckActionGate(ctx, nil, GateInput{Tier: 3, ExplicitConfirm: true, Now: now})
	if res.Allowed || res.Decision != DecisionBlock {
		t.Fatalf("tier3 must be blocked, got %+v", res)
	}
	res = CheckActionGate(ctx, nil, GateInput{Tier: 0, Now: now})
	if !res.Allowed || res.Reason != "read_only" {
		t.Fatalf("read-only must be allowed, got %+v", res)
	}
}
