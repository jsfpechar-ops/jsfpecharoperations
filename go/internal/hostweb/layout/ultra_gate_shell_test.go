package layout

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// With UBYHOST_ULTRA_ENABLED unset, an Ultra host gets the Standard shell:
// no Ultra sidebar, no Ultra tab bar and no link to the inbox, even with the
// PMS runtime on.
func TestUltraShellIsDarkWithoutGate(t *testing.T) {
	env := func(k string) string {
		switch k {
		case "UBYHOST_PMS_ENABLED", "UBYHOST_PMS_EMAILS":
			if k == "UBYHOST_PMS_EMAILS" {
				return "host@example.com"
			}
			return "1"
		case "UBYHOST_BILLING_ENABLED":
			return "1"
		}
		return getenv(k)
	}
	sh := goldenShell(goldenCase{SignedIn: true, DisplayName: "Host", Username: "host@example.com"})
	sh.Billing = billingRow{Plan: "ultra", Status: "active", PeriodEnd: "2027-01-10T00:00:00"}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/?lang=en", nil)
	page := Page{V2: true}
	if err := render(w, r, Env{Getenv: env, Now: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}, sh, "GOLDEN-CSRF", page, goldenTemplates(t), "golden", map[string]any{"Value": "v"}); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	for _, banned := range []string{`ultra-side`, `ultra-tabbar`, `href="/inbox"`} {
		if strings.Contains(body, banned) {
			t.Errorf("dark Ultra host shell contains %q", banned)
		}
	}
}
