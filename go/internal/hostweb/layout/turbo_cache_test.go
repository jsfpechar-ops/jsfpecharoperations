package layout

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTurboCacheMetaTag(t *testing.T) {
	tpl := goldenTemplates(t)
	sh := goldenShell(goldenCase{SignedIn: true, DisplayName: "Host", Username: "host"})
	env := Env{Getenv: getenv, Now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}

	t.Run("read-only page opts into turbo cache", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/?lang=en", nil)
		p := Page{Title: "Overview", Nav: "dashboard", V2: true, TurboCache: "cache"}
		if err := render(w, r, env, sh, "GOLDEN-CSRF", p, tpl, "golden", map[string]any{"Value": "v"}); err != nil {
			t.Fatal(err)
		}
		body := w.Body.String()
		if !strings.Contains(body, `<meta name="turbo-cache-control" content="cache">`) {
			t.Fatalf("expected turbo-cache-control content=cache")
		}
	})

	t.Run("default sensitive or form page stays no-cache", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/settings/security?lang=en", nil)
		p := Page{Title: "Security", Nav: "settings", V2: true}
		if err := render(w, r, env, sh, "GOLDEN-CSRF", p, tpl, "golden", map[string]any{"Value": "v"}); err != nil {
			t.Fatal(err)
		}
		body := w.Body.String()
		if !strings.Contains(body, `<meta name="turbo-cache-control" content="no-cache">`) {
			t.Fatalf("expected turbo-cache-control content=no-cache")
		}
		if strings.Contains(body, `<meta name="turbo-cache-control" content="cache">`) {
			t.Fatalf("sensitive page must not opt into turbo cache")
		}
	})

	t.Run("auth or no-nav page omits turbo cache opt-in", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/login?lang=en", nil)
		shNoNav := shell{SignedIn: false}
		p := Page{Title: "Login", V2: true}
		if err := render(w, r, env, shNoNav, "GOLDEN-CSRF", p, tpl, "golden", map[string]any{"Value": "v"}); err != nil {
			t.Fatal(err)
		}
		body := w.Body.String()
		if strings.Contains(body, `<meta name="turbo-cache-control" content="cache">`) {
			t.Fatalf("no-nav auth page must not emit turbo-cache-control=cache")
		}
	})
}
