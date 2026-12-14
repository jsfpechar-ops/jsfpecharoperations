package layout

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

var (
	ultraSideLinkRE = regexp.MustCompile(`<a class="nav( on)?" href="([^"]+)"`)
	ultraTabbarRE   = regexp.MustCompile(`<a href="([^"]+)"`)
)

func ultraShellEnv(k string) string {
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

func renderUltraShell(t *testing.T, role string, p Page) string {
	t.Helper()
	sh := goldenShell(goldenCase{SignedIn: true, DisplayName: "Host", Username: "host@example.com"})
	sh.Billing = billingRow{Plan: "ultra", Status: "active", PeriodEnd: "2027-01-10T00:00:00"}
	if role != "" {
		sh.WorkspaceRole = role
		sh.NavHidden = delegatedNavHidden(role)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/?lang=en", nil)
	env := Env{Getenv: ultraShellEnv, Now: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}
	p.V2 = true
	if err := render(w, r, env, sh, "GOLDEN-CSRF", p, goldenTemplates(t), "golden", map[string]any{"Value": "v"}); err != nil {
		t.Fatal(err)
	}
	return w.Body.String()
}

func ultraSideNav(body string) (hrefs, on []string) {
	start := strings.Index(body, `<aside class="side ultra-side"`)
	if start < 0 {
		return nil, nil
	}
	end := strings.Index(body[start:], `<details class="me-menu`)
	side := body[start : start+end]
	for _, m := range ultraSideLinkRE.FindAllStringSubmatch(side, -1) {
		hrefs = append(hrefs, m[2])
		if m[1] != "" {
			on = append(on, m[2])
		}
	}
	return hrefs, on
}

func ultraTabbarHrefs(body string) []string {
	start := strings.Index(body, `<nav class="ui-tabbar ultra-tabbar"`)
	if start < 0 {
		return nil
	}
	end := strings.Index(body[start:], "</nav>")
	var hrefs []string
	for _, m := range ultraTabbarRE.FindAllStringSubmatch(body[start:start+end], -1) {
		hrefs = append(hrefs, m[1])
	}
	return hrefs
}

func TestUltraSidebarIsTwoTwoTwo(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Today", Nav: "dashboard"})
	hrefs, on := ultraSideNav(body)
	want := []string{"/", "/apartments", "/inbox", "/calendar", "/reservations", "/stay-fees"}
	if !reflect.DeepEqual(hrefs, want) {
		t.Fatalf("sidebar hrefs = %v, want %v", hrefs, want)
	}
	if !reflect.DeepEqual(on, []string{"/"}) {
		t.Fatalf("active sidebar links = %v, want [/]", on)
	}
	start := strings.Index(body, `<aside class="side ultra-side"`)
	end := strings.Index(body[start:], `<details class="me-menu`)
	for _, gone := range []string{"Leon: Suggest", "Leon: Navrhovat", "ultra-autopilot", "Compliance"} {
		if strings.Contains(body[start:start+end], gone) {
			t.Errorf("sidebar still contains %q", gone)
		}
	}
	for _, label := range []string{"Guests &amp; rates", "Authorities &amp; finance"} {
		if !strings.Contains(body, label) {
			t.Errorf("sidebar section label %q missing", label)
		}
	}
}

func TestUltraPhoneTabbarHasPropertiesNotChannels(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Today", Nav: "dashboard"})
	want := []string{"/", "/inbox", "/calendar", "/apartments", "/settings"}
	if got := ultraTabbarHrefs(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("phone tabbar hrefs = %v, want %v", got, want)
	}
}

func TestUltraStatementsHighlightsStayFeesAndItsTab(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Statements", Nav: "stay_fees", Section: "statements"})
	_, on := ultraSideNav(body)
	if !reflect.DeepEqual(on, []string{"/stay-fees"}) {
		t.Fatalf("active sidebar links = %v, want [/stay-fees]", on)
	}
	if !strings.Contains(body, `href="/statements" aria-current="page"`) {
		t.Fatalf("statements tab is not the current finance tab")
	}
	if !strings.Contains(body, `href="/stay-fees"`) || !strings.Contains(body, `href="/invoices"`) {
		t.Fatalf("finance tabs must list Poplatky z pobytu and Faktury")
	}
}

func TestUltraInvoicesHighlightsStayFeesAndItsTab(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Invoices", Nav: "invoices", Section: "invoices"})
	_, on := ultraSideNav(body)
	if !reflect.DeepEqual(on, []string{"/stay-fees"}) {
		t.Fatalf("active sidebar links = %v, want [/stay-fees]", on)
	}
	if !strings.Contains(body, `href="/invoices" aria-current="page"`) {
		t.Fatalf("invoices tab is not the current finance tab")
	}
}

func TestUltraReviewsHighlightsMessagesAndItsTab(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Reviews", Nav: "inbox", Section: "reviews"})
	_, on := ultraSideNav(body)
	if !reflect.DeepEqual(on, []string{"/inbox"}) {
		t.Fatalf("active sidebar links = %v, want [/inbox]", on)
	}
	if !strings.Contains(body, `href="/reviews" aria-current="page"`) {
		t.Fatalf("reviews tab is not the current guest tab")
	}
	if !strings.Contains(body, `href="/inbox"`) {
		t.Fatalf("guest tabs must list Zprávy")
	}
}

func TestUltraReceptionSeesOnlyPermittedSidebarLinks(t *testing.T) {
	body := renderUltraShell(t, team.RoleReception, Page{Title: "Messages", Nav: "inbox"})
	hrefs, _ := ultraSideNav(body)
	if want := []string{"/inbox", "/calendar"}; !reflect.DeepEqual(hrefs, want) {
		t.Fatalf("reception sidebar hrefs = %v, want %v", hrefs, want)
	}
	if strings.Contains(body, `href="/statements"`) {
		t.Fatalf("reception must not see the statements tab")
	}
}

func TestUltraSectionTabsOnlyWhenRequested(t *testing.T) {
	body := renderUltraShell(t, "", Page{Title: "Calendar", Nav: "calendar"})
	if strings.Contains(body, `data-sub-tabs`) {
		t.Fatalf("a page without Section must render no section tab bar")
	}
}

func TestUltraShellCSSStylesV2PhoneTabbarAndMoreSheet(t *testing.T) {
	cssPath := filepath.Join("..", "..", "..", "..", "static", "ultra-shell.css")
	raw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	css := string(raw)
	for _, want := range []string{
		"body.v2 .ultra-tabbar",
		"@media (max-width: 1023px)",
		"position: fixed;",
		"flex-direction: column;",
		"body.v2 #more-sheet.ui-dialog",
		"body.v2 #more-sheet .ui-sheet",
		"body.v2 #more-sheet .ui-menu-item",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("static/ultra-shell.css missing %q (host2.css is not loaded on body.v2)", want)
		}
	}
}
