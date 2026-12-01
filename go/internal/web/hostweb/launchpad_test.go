package hostweb

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

func TestBuildLaunchpadMilestonesAndDismissal(t *testing.T) {
	if lp := buildLaunchpad(nil, 0, false, activationFacts{}); lp.Show {
		t.Fatal("0 properties must not show launchpad")
	}

	apts := []apartmentRow{{ID: 42, Name: "Sun Flat", Active: true}}

	lp1 := buildLaunchpad(apts, 0, false, activationFacts{})
	if !lp1.Show || lp1.Done != 1 || lp1.Total != 4 || lp1.Next == nil || lp1.Next.ID != "calendar" || lp1.Next.URL != "/apartments/42/setup/calendar" {
		t.Fatalf("stage 1 launchpad = %+v", lp1)
	}

	lp2 := buildLaunchpad(apts, 1, false, activationFacts{})
	if !lp2.Show || lp2.Done != 2 || lp2.Next == nil || lp2.Next.ID != "guest" || lp2.Next.URL != "/apartments/42/setup/guest_link" {
		t.Fatalf("stage 2 launchpad = %+v", lp2)
	}

	lp3 := buildLaunchpad(apts, 0, false, activationFacts{ManualStays: 1, RealGuests: 2})
	if !lp3.Show || lp3.Done != 3 || lp3.Next == nil || lp3.Next.ID != "police" || lp3.Next.URL != "/apartments/42/setup/police" {
		t.Fatalf("stage 3 launchpad = %+v", lp3)
	}

	lp4 := buildLaunchpad(apts, 1, false, activationFacts{RealGuests: 1, PoliceConnected: 1})
	if lp4.Show || lp4.Done != 4 || lp4.Next != nil {
		t.Fatalf("all 4 done must hide launchpad: %+v", lp4)
	}

	lpDismissed := buildLaunchpad(apts, 0, true, activationFacts{})
	if lpDismissed.Show {
		t.Fatalf("dismissed onboarding must hide launchpad: %+v", lpDismissed)
	}
}

func TestPickCelebrationBanner(t *testing.T) {
	if c := pickCelebrationBanner(activationFacts{}); c != nil {
		t.Fatalf("empty facts should show no celebration, got %+v", c)
	}
	if c := pickCelebrationBanner(activationFacts{RealGuests: 1}); c == nil || c.Kind != "first_guest" || c.Milestone != 1 {
		t.Fatalf("first guest = %+v", c)
	}
	if c := pickCelebrationBanner(activationFacts{RealGuests: 1, LastCelebrated: 1}); c != nil {
		t.Fatalf("dismissed first guest should not reappear: %+v", c)
	}
	if c := pickCelebrationBanner(activationFacts{RealGuests: 1, AcceptedFilings: 1, LastCelebrated: 1}); c == nil || c.Kind != "first_receipt" || c.Milestone != 2 {
		t.Fatalf("first receipt after guest dismissed = %+v", c)
	}
	if c := pickCelebrationBanner(activationFacts{RealGuests: 3, AcceptedFilings: 2, LastCelebrated: 2}); c != nil {
		t.Fatalf("both dismissed should show nothing: %+v", c)
	}
}

func TestDashboardWelcomeLaunchpadAndCelebrationRender(t *testing.T) {
	at := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	env := layout.Env{Getenv: func(string) string { return "" }, Now: at}
	renderDash := func(lang string, pd dashboardPage) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: lang})
		rec := httptest.NewRecorder()
		p := layout.Page{Title: "Dashboard", Nav: "dashboard", BodyKind: "detail", V2: true}
		if err := layout.RenderPinnedCSRF(rec, req, env, nil, p, dashTemplates, "dashboard", pd); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String()
	}

	// 0 apartments: Welcome Launch card (CS, EN, VI) with demo block intact.
	welcomeCS := renderDash("cs", dashboardPage{
		DashboardData: DashboardData{Lang: "cs", DemoAvailable: true},
	})
	for _, want := range []string{
		"data-dash-welcome",
		"Vítejte v UbyHostu",
		"Jak probíhá každý pobyt",
		"1. Přijde rezervace",
		"2. Host vyplní formulář z mobilu",
		"3. UbyHost nahlásí policii",
		"4. Kniha a poplatek hotové",
		`href="/welcome/property"`,
		"Přidat první ubytování (2 min)",
		`href="/welcome?tour=1"`,
		"Jak to funguje",
		`action="/demo"`,
	} {
		if !strings.Contains(welcomeCS, want) {
			t.Errorf("CS welcome card missing %q", want)
		}
	}
	if strings.Contains(welcomeCS, "—") {
		t.Error("CS welcome card contains forbidden em dash")
	}

	welcomeEN := renderDash("en", dashboardPage{
		DashboardData: DashboardData{Lang: "en"},
	})
	for _, want := range []string{"Welcome to UbyHost", "Add first property (2 min)", "How it works"} {
		if !strings.Contains(welcomeEN, want) {
			t.Errorf("EN welcome card missing %q", want)
		}
	}

	// >= 1 apartment: 4-milestone Launchpad card + calm green celebration banner.
	apts := []apartmentRow{{ID: 42, Name: "Sun Flat", Active: true}}
	lp := buildLaunchpad(apts, 1, false, activationFacts{})
	cel := pickCelebrationBanner(activationFacts{RealGuests: 1})
	dashCS := renderDash("cs", dashboardPage{
		DashboardData: DashboardData{
			Lang:       "cs",
			Apartments: apts,
			FeedCount:  1,
			Weekdays:   weekdays("cs"),
		},
		Launchpad:   lp,
		Celebration: cel,
	})
	for _, want := range []string{
		"data-dash-launchpad",
		"První kroky k plnému provozu",
		"Hotovo 2 ze 4",
		`href="/apartments/42/setup/guest_link"`,
		`action="/onboarding/dismiss"`,
		`data-dash-celebration="first_guest"`,
		"První host se zaregistroval sám! Údaje už máte bez přepisování v UbyHostu.",
		`action="/celebrations/dismiss"`,
		`name="milestone" value="1"`,
	} {
		if !strings.Contains(dashCS, want) {
			t.Errorf("CS dashboard launchpad/celebration missing %q", want)
		}
	}
	if strings.Contains(dashCS, "—") {
		t.Error("CS dashboard contains forbidden em dash")
	}
}
