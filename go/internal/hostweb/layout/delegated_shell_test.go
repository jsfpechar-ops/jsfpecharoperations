package layout

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDelegatedShellBrandAndNoOwnerTrialPill(t *testing.T) {
	tpl := goldenTemplates(t)
	now := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		delegated bool
	}{{"owner", false}, {"delegated", true}}
	shellEnv := func(k string) string {
		switch k {
		case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
			return "1"
		case "UBYHOST_PMS_EMAILS":
			return "host@example.com"
		case "UBYHOST_BILLING_ENABLED":
			return "1"
		}
		return getenv(k)
	}
	for _, c := range cases {
		sh := goldenShell(goldenCase{SignedIn: true, DisplayName: "Host", Username: "host@example.com"})
		sh.Billing = billingRow{Status: "trialing", TrialEndsAt: "2026-11-27T00:00:00"}
		sh.Delegated = c.delegated
		if c.delegated {
			sh.HomeHref = "/calendar"
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/?lang=en", nil)
		env := Env{Getenv: shellEnv, Now: now}
		p := Page{Title: "Overview", Nav: "dashboard"}
		if err := render(w, r, env, sh, "GOLDEN-CSRF", p, tpl, "golden", map[string]any{"Value": "v"}); err != nil {
			t.Fatal(err)
		}
		body := w.Body.String()
		if c.delegated {
			if strings.Contains(body, "trial-pill") {
				t.Errorf("delegated shell must render no trial pill")
			}
			continue
		}
		if !strings.Contains(body, "trial-pill") {
			t.Errorf("owner shell with a trial must show the trial pill")
		}
	}
}
