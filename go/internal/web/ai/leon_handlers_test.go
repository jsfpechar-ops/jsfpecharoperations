package ai

// Tests of the Leon setup wizard routes on PostgreSQL.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func leonNewRig(t *testing.T, extra map[string]string) *havelRig {
	t.Helper()
	env := map[string]string{"UBYHOST_AI_FEATURES": "havel,leon"}
	for k, v := range extra {
		env[k] = v
	}
	g := havelNewRig(t, env)
	for _, route := range LeonRoutes(HavelDeps{Pool: g.pool, Env: g.env, Now: func() time.Time { return havelTNow }, Model: g.model}) {
		g.mux.Handle(route.Pattern, route.Handler)
	}
	havelExec(t, g.pool, `UPDATE apartment SET leon_enabled = 0, leon_terms_version = NULL WHERE id = 11`)
	return g
}

func (g *havelRig) leonOn() {
	havelExec(g.t, g.pool, `UPDATE apartment SET leon_enabled = 1, leon_terms_version = '2026-10-25' WHERE id = 11`)
}

func (g *havelRig) cards(states map[string]string) {
	for kind, state := range states {
		havelExec(g.t, g.pool, `INSERT INTO guide_item (apartment_id, topic, kind, state, created_at, updated_at) VALUES (11, 'arrival', '`+kind+`', '`+state+`', 'x', 'x')`)
	}
}

var leonMust = []string{"checkin", "wifi", "heating", "checkout", "emergency"}

func (g *havelRig) live() {
	m := map[string]string{}
	for _, k := range leonMust {
		m[k] = "done"
	}
	g.cards(m)
	havelExec(g.t, g.pool, `UPDATE apartment SET guide_published = TRUE WHERE id = 11`)
}

const leonBase = "/apartments/11/leon/setup"

func TestLeonGatesAndErrors(t *testing.T) {
	g := leonNewRig(t, nil)
	rec := g.do(havelReq{method: "GET", path: leonBase, signedOut: true})
	if rec.Code != 303 || rec.Header().Get("Location") != "/login?next="+leonBase {
		t.Errorf("signed out: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = g.do(havelReq{method: "GET", path: "/apartments/abc/leon/setup", signedOut: true})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"type":"int_parsing"`) {
		t.Errorf("a bad id is a 422 before the login: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/apartments/13/leon/setup"} {
		rec = g.do(havelReq{method: "GET", path: path})
		if rec.Code != 404 || rec.Body.String() != `{"detail":"Not Found"}` {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	rec = g.do(havelReq{method: "GET", path: "/apartments/11/leon/setup/cards"})
	if rec.Code != 303 || rec.Header().Get("Location") != leonBase {
		t.Errorf("cards on offered apt: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = g.do(havelReq{method: "GET", path: "/apartments/99/leon/setup/cards"})
	if rec.Code != 404 {
		t.Errorf("cards wrong apt: %d", rec.Code)
	}
	havelExec(t, g.pool, `UPDATE apartment SET archived_at = '2026-02-01' WHERE id = 11`)
	if rec = g.do(havelReq{method: "GET", path: leonBase}); rec.Code != 404 {
		t.Errorf("an archived property is a 404: %d", rec.Code)
	}
	havelExec(t, g.pool, `UPDATE apartment SET archived_at = NULL WHERE id = 11`)
	if rec = g.do(havelReq{method: "GET", path: leonBase + "/nope"}); rec.Code != 404 {
		t.Errorf("an unknown step is a 404: %d", rec.Code)
	}
	for _, c := range [][3]string{{"PUT", leonBase, "GET, POST"}, {"HEAD", leonBase, "GET, POST"}, {"POST", leonBase + "/cards", "GET"}, {"DELETE", leonBase + "/try", "GET"}} {
		rec = g.do(havelReq{method: c[0], path: c[1], signedOut: true})
		if rec.Code != 405 || rec.Header().Get("Allow") != c[2] {
			t.Errorf("%s %s: %d %q", c[0], c[1], rec.Code, rec.Header().Get("Allow"))
		}
	}
	rec = g.do(havelReq{method: "POST", path: leonBase, form: url.Values{"action": {"finish"}}, noToken: true})
	if rec.Code != 303 || rec.Header().Get("Location") != "/login?notice=form_expired" {
		t.Errorf("POST without a token: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Leon is not offered: feature off, plan paused, owner off the test list.
	for name, extra := range map[string]map[string]string{"feature": {"UBYHOST_AI_FEATURES": "havel"}, "test list": {"UBYHOST_AI_TEST_EMAILS": "other@example.test"}} {
		g2 := leonNewRig(t, extra)
		if rec := g2.do(havelReq{method: "GET", path: leonBase}); rec.Code != 404 {
			t.Errorf("%s: Leon not offered must be a 404, got %d", name, rec.Code)
		}
	}
	g3 := leonNewRig(t, map[string]string{"UBYHOST_BILLING_ENABLED": "1"})
	havelExec(t, g3.pool, `INSERT INTO billing_account (owner_user_id, status, plan, updated_at) VALUES (1, 'paused', 'standard', '2026-01-01')`)
	if rec := g3.do(havelReq{method: "GET", path: leonBase}); rec.Code != 404 {
		t.Errorf("a paused plan is a 404: %d", rec.Code)
	}
}

func TestLeonEntryPicksTheFirstStepToDo(t *testing.T) {
	g := leonNewRig(t, nil)
	where := func() string {
		rec := g.do(havelReq{method: "GET", path: leonBase})
		if rec.Code != 303 {
			t.Fatalf("entry: %d", rec.Code)
		}
		loc := rec.Header().Get("Location")
		if strings.HasPrefix(loc, "/apartments/11/leon") && !strings.Contains(loc, "/setup/") {
			return "leon"
		}
		return strings.TrimPrefix(loc, leonBase+"/")
	}
	if got := where(); got != "guide" {
		t.Errorf("not live: %s", got)
	}
	g.live()
	if got := where(); got != "terms" {
		t.Errorf("live, terms pending: %s", got)
	}
	havelExec(t, g.pool, `UPDATE apartment SET leon_terms_version = '2026-10-25', leon_enabled = 0 WHERE id = 11`)
	if got := where(); got != "switch_on" {
		t.Errorf("terms accepted, Leon off: %s", got)
	}
	g.leonOn()
	if got := where(); got != "leon" {
		t.Errorf("Leon on and live: %s", got)
	}
}

func TestLeonStepPages(t *testing.T) {
	g := leonNewRig(t, nil)
	get := func(step string) (int, string, http.Header) {
		rec := g.do(havelReq{method: "GET", path: leonBase + "/" + step})
		return rec.Code, rec.Body.String(), rec.Header()
	}
	for _, c := range []struct{ step, want string }{
		{"import", leonBase}, {"cards", leonBase},
	} {
		rec := g.do(havelReq{method: "GET", path: leonBase + "/" + c.step})
		if rec.Code != 303 || rec.Header().Get("Location") != c.want {
			t.Errorf("%s legacy: %d %q", c.step, rec.Code, rec.Header().Get("Location"))
		}
	}
	rec := g.do(havelReq{method: "GET", path: leonBase + "/done"})
	if rec.Code != 303 || rec.Header().Get("Location") != "/apartments/11/leon" {
		t.Errorf("done legacy: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	code, body, h := get("guide")
	if code != 200 || h.Get("Cache-Control") != "no-store" || !strings.Contains(body, `data-leon-setup-step="guide"`) || !strings.Contains(body, havelTxtLeon("leon_setup.guide.off")) {
		t.Errorf("guide: %d", code)
	}
	g.live()
	_, body, _ = get("terms")
	if !strings.Contains(body, `id="leon-terms"`) || !strings.Contains(body, `name="action" value="accept"`) {
		t.Error("terms step")
	}
	havelExec(t, g.pool, `UPDATE apartment SET leon_terms_version = '2026-10-25' WHERE id = 11`)
	_, body, _ = get("switch_on")
	if !strings.Contains(body, `name="action" value="on"`) || !strings.Contains(body, havelTxtLeon("leon_page.switch_on")) {
		t.Error("switch_on step")
	}
	g.leonOn()
	g3 := leonNewRig(t, nil)
	g3.leonOn()
	g3.live()
	rec = g3.do(havelReq{method: "GET", path: leonBase + "/try"})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "data-leon-try-form") {
		t.Errorf("try preview: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `href="/apartments/11/leon"`) || strings.Contains(rec.Body.String(), `leon/setup/switch_on`) {
		t.Error("try back should go to leon management")
	}
	g4 := leonNewRig(t, nil)
	g4.live()
	if rec := g4.do(havelReq{method: "GET", path: leonBase + "/try"}); rec.Code != 303 || rec.Header().Get("Location") != "/apartments/11/leon" {
		t.Errorf("try gate when Leon off: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestLeonWizardAllowsEarlierSteps(t *testing.T) {
	g := leonNewRig(t, nil)
	g.live()
	if rec := g.do(havelReq{method: "GET", path: leonBase + "/guide"}); rec.Code != 200 {
		t.Errorf("guide while on terms: %d", rec.Code)
	}
	havelExec(t, g.pool, `UPDATE apartment SET leon_terms_version = '2026-10-25', leon_enabled = 0 WHERE id = 11`)
	for _, step := range []string{"guide", "terms"} {
		if rec := g.do(havelReq{method: "GET", path: leonBase + "/" + step}); rec.Code != 200 {
			t.Errorf("%s while on switch_on: %d", step, rec.Code)
		}
	}
	body := g.do(havelReq{method: "GET", path: leonBase + "/terms"}).Body.String()
	if strings.Contains(body, `id="leon-terms"`) {
		t.Error("terms already accepted: no checkbox")
	}
}

func havelTxtLeon(key string) string {
	return strings.NewReplacer("&", "&amp;", "'", "&#39;", "\"", "&#34;", "<", "&lt;", ">", "&gt;").Replace(leonStrings.T("en", key, nil))
}

func TestLeonSaveRedirects(t *testing.T) {
	g := leonNewRig(t, nil)
	for action, want := range map[string]string{
		"skip_import": "/apartments/11/leon",
		"finish":      "/apartments/11/leon",
		"other":       leonBase,
		"":            leonBase,
	} {
		rec := g.do(havelReq{method: "POST", path: leonBase, form: url.Values{"action": {action}}})
		if rec.Code != 303 || rec.Header().Get("Location") != want {
			t.Errorf("action %q: %d %q, want %q", action, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	if rec := g.do(havelReq{method: "POST", path: "/apartments/13/leon/setup", form: url.Values{"action": {"finish"}}}); rec.Code != 404 {
		t.Errorf("a foreign property: %d", rec.Code)
	}
	if len(g.model.calls) != 0 {
		t.Error("the wizard pages never call the model")
	}
}
