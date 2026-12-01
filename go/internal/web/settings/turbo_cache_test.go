package settings

import "testing"

func TestTurboCacheForGroup(t *testing.T) {
	for _, g := range []string{"", "account", "data", "technical", "help", "phone"} {
		if got := turboCacheForGroup(g); got != "cache" {
			t.Fatalf("group %q: got %q, want %q", g, got, "cache")
		}
	}
	if got := turboCacheForGroup("security"); got != "" {
		t.Fatalf("security group must stay no-cache (empty), got %q", got)
	}
}
