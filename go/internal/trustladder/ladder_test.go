package trustladder

import (
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
)

func TestLevelFromAutomationMode(t *testing.T) {
	cases := map[string]Level{
		"immediate":   LevelAutopilot,
		" Autopilot ": LevelAutopilot,
		"scheduled":   LevelSupervised,
		"supervised":  LevelSupervised,
		"":            LevelManual,
		"other":       LevelManual,
	}
	for in, want := range cases {
		if got := LevelFromAutomationMode(in); got != want {
			t.Errorf("LevelFromAutomationMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEvaluateAutonomyTier3AlwaysBlocked(t *testing.T) {
	clean := &actions.CleanCheckResult{ReadyToAutoFile: true}
	for _, lvl := range []Level{LevelManual, LevelSupervised, LevelAutopilot} {
		d, reason := EvaluateAutonomy(lvl, 3, true, clean)
		if d != DecisionBlock || reason != "tier3_hard_blocked" {
			t.Errorf("level %q tier 3: got %q/%q", lvl, d, reason)
		}
	}
}

func TestEvaluateAutonomyUbyPortAutoFile(t *testing.T) {
	clean := &actions.CleanCheckResult{ReadyToAutoFile: true}
	if d, _ := EvaluateAutonomy(LevelAutopilot, 2, true, clean); d != DecisionAllow {
		t.Errorf("autopilot clean stay: got %q, want allow", d)
	}
	if d, _ := EvaluateAutonomy(LevelSupervised, 2, true, clean); d != DecisionRequireApproval {
		t.Errorf("supervised clean stay: got %q, want require_approval", d)
	}
	if d, _ := EvaluateAutonomy(LevelAutopilot, 2, true, nil); d != DecisionRequireApproval {
		t.Errorf("autopilot without clean check: got %q, want require_approval", d)
	}
	blocked := &actions.CleanCheckResult{ReadyToAutoFile: true, Blockers: []actions.CleanBlocker{{}}}
	if d, _ := EvaluateAutonomy(LevelAutopilot, 2, true, blocked); d != DecisionRequireApproval {
		t.Errorf("autopilot with blockers: got %q, want require_approval", d)
	}
}

func TestEvaluateAutonomyTiers(t *testing.T) {
	cases := []struct {
		level Level
		tier  int
		want  Decision
	}{
		{LevelManual, 0, DecisionAllow},
		{LevelManual, 1, DecisionRequireApproval},
		{LevelSupervised, 1, DecisionRequireApproval},
		{LevelAutopilot, 1, DecisionAllow},
		{LevelAutopilot, 2, DecisionRequireApproval},
	}
	for _, c := range cases {
		if d, _ := EvaluateAutonomy(c.level, c.tier, false, nil); d != c.want {
			t.Errorf("level %q tier %d: got %q, want %q", c.level, c.tier, d, c.want)
		}
	}
}

func TestSuggestUpgradeBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		level    Level
		stays    int
		rejected int
		pct      float64
		want     bool
	}{
		{"already autopilot", LevelAutopilot, 10, 0, 100, false},
		{"exactly 5 stays at 90pct", LevelSupervised, 5, 0, 90.0, true},
		{"4 stays", LevelSupervised, 4, 0, 100, false},
		{"rejected filing blocks", LevelSupervised, 10, 1, 100, false},
		{"89.9pct", LevelSupervised, 10, 0, 89.9, false},
	}
	for _, c := range cases {
		got, _ := SuggestUpgrade(c.level, c.stays, c.rejected, c.pct)
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
