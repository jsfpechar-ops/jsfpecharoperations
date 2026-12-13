package billing

import "testing"

func envOf(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestResolveCapabilities(t *testing.T) {
	on := Capabilities{HasPMS: true, HasInbox: true, HasARI: true, HasReviews: true}
	off := Capabilities{}
	cases := []struct {
		name   string
		plan   string
		status string
		email  string
		env    map[string]string
		want   Capabilities
	}{
		{"ultra active with flag on", "ultra", "active", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, on},
		{"ultra trialing with flag on", "ultra", "trialing", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, on},
		{"ultra active without flag", "ultra", "active", "host@example.com", nil, off},
		{"ultra active with flag 0", "ultra", "active", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "0"}, off},
		{"standard stays off with flag on", "standard", "active", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, off},
		{"max stays off with flag on", "max", "active", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, off},
		{"ultra paused fails closed", "ultra", "paused", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, off},
		{"ultra canceling keeps access to period end", "ultra", "canceling", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, on},
		{"ultra overdue fails closed", "ultra", "overdue", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, off},
		{"ultra trial_pending fails closed", "ultra", "trial_pending", "host@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}, off},
		{"pilot email on standard with empty flag stays off (no split-brain)", "standard", "active", "Pilot@Example.com", map[string]string{"UBYHOST_PMS_EMAILS": "other@example.com, pilot@example.com"}, off},
		{"pilot email with flag 1", "standard", "trialing", "pilot@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_PMS_EMAILS": "pilot@example.com"}, on},
		{"pilot email with flag 0 stays off", "ultra", "active", "pilot@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "0", "UBYHOST_PMS_EMAILS": "pilot@example.com"}, off},
		{"pilot email but paused fails closed", "standard", "paused", "pilot@example.com", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_PMS_EMAILS": "pilot@example.com"}, off},
		{"empty email never matches allowlist", "standard", "active", "", map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_PMS_EMAILS": ","}, off},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ResolveCapabilities(c.plan, c.status, c.email, envOf(c.env))
			if got != c.want {
				t.Fatalf("want %+v, got %+v", c.want, got)
			}
		})
	}
}

func TestPMSEnabled(t *testing.T) {
	if !PMSEnabled(envOf(map[string]string{"UBYHOST_PMS_ENABLED": " 1 "})) {
		t.Fatal("flag 1 must enable PMS")
	}
	for _, v := range []string{"", "0", "true", "yes"} {
		if PMSEnabled(envOf(map[string]string{"UBYHOST_PMS_ENABLED": v})) {
			t.Fatalf("flag %q must not enable PMS", v)
		}
	}
}
