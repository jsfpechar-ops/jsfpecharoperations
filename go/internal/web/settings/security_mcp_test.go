package settings

import "testing"

func TestMCPFeatureEnabled(t *testing.T) {
	t.Parallel()
	cases := []struct {
		val string
		on  bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"off", false},
		{"no", false},
		{"  ON  ", true},
		{"1", true},
		{"true", true},
		{"yes", true},
	}
	for _, tc := range cases {
		got := mcpFeatureEnabled(func(k string) string {
			if k == "UBYHOST_MCP_ENABLED" {
				return tc.val
			}
			return ""
		})
		if got != tc.on {
			t.Errorf("UBYHOST_MCP_ENABLED=%q: got %v want %v", tc.val, got, tc.on)
		}
	}
	if mcpFeatureEnabled(nil) {
		t.Fatal("nil getenv must be off")
	}
}

// Default installs hide the MCP shortcut on Security until the owner enables it.
func TestSettingsSecurityMCPSection(t *testing.T) {
	pool := testPool(t)
	seed(t, pool)
	seedDevices(t, pool)

	off := body(t, pool, httpsEnv(), "/settings/security", 2, 0, "en")
	mustNotContain(t, "mcp off", off, `id="settings-mcp"`, `href="/settings/mcp"`, "AI &amp; MCP")

	onEnv := httpsEnv()
	onEnv["UBYHOST_MCP_ENABLED"] = "1"
	on := body(t, pool, onEnv, "/settings/security", 2, 0, "en")
	mustContain(t, "mcp on", on,
		`<div class="settings-action-list" id="settings-mcp">`,
		`<strong>AI &amp; MCP</strong>`,
		`<small>Claude, Cursor, ChatGPT</small>`,
		`<a class="ui-btn ui-btn-secondary ui-btn-compact" href="/settings/mcp">MCP</a>`,
	)
	inOrder(t, "mcp placement", on, `id="settings-passkeys"`, `Two-factor`, `id="settings-mcp"`)
}
