package guideimport

import (
	"strings"
	"testing"
)

func TestMockDraftsAreValidKindsWithinLimits(t *testing.T) {
	known := map[string]bool{}
	for _, k := range Kinds {
		known[k.Kind] = true
	}
	seen := map[string]bool{}
	for _, d := range mockDrafts {
		if !known[d.Kind] {
			t.Errorf("mock kind %q is not a built-in kind", d.Kind)
		}
		if seen[d.Kind] {
			t.Errorf("mock kind %q listed twice", d.Kind)
		}
		seen[d.Kind] = true
		if strings.TrimSpace(d.Steps) == "" {
			t.Errorf("mock kind %q has no steps", d.Kind)
		}
		if n := len([]rune(d.Location)); n > Limits["location"] {
			t.Errorf("mock kind %q location is %d runes", d.Kind, n)
		}
		if n := len([]rune(d.Steps)); n > Limits["steps"] {
			t.Errorf("mock kind %q steps is %d runes", d.Kind, n)
		}
		if n := len([]rune(d.WatchOut)); n > Limits["watch_out"] {
			t.Errorf("mock kind %q watch_out is %d runes", d.Kind, n)
		}
		for _, text := range []string{d.Location, d.Steps, d.WatchOut} {
			if strings.ContainsAny(text, "\u2013\u2014") {
				t.Errorf("mock kind %q uses an en or em dash", d.Kind)
			}
		}
	}
}

func TestMockDraftsLeaveHostOnlyDetailsOut(t *testing.T) {
	for _, kind := range []string{"wifi", "keys"} {
		for _, d := range mockDrafts {
			if d.Kind == kind {
				t.Errorf("mock seeds host-only kind %q, the must-have checklist should ask for it", kind)
			}
		}
	}
}
