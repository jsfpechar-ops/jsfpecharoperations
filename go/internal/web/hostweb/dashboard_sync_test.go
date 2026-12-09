package hostweb

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

func renderDashboardForSync(t *testing.T, lang string, pd dashboardPage) string {
	t.Helper()
	if pd.Apartments == nil {
		pd.Apartments = []apartmentRow{{ID: 7, Name: "Vinohrady", Active: true}}
	}
	env := layout.Env{Getenv: func(string) string { return "" }, Now: time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: lang})
	rec := httptest.NewRecorder()
	p := layout.Page{Title: "Dashboard", Nav: "dashboard", BodyKind: "detail", V2: true}
	if err := layout.RenderPinnedCSRF(rec, req, env, nil, p, dashTemplates, "dashboard", pd); err != nil {
		t.Fatal(err)
	}
	return rec.Body.String()
}

func TestDashboardSyncButtonByView(t *testing.T) {
	cases := []struct {
		name      string
		lang      string
		label     string
		page      dashboardPage
		wantForms int
	}{
		{
			name:      "dashboard with feed and no stays shows one header sync",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 2}},
			wantForms: 1,
		},
		{
			name:      "dashboard in cs uses czech label",
			lang:      "cs",
			label:     "Aktualizovat kalendáře",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "cs", FeedCount: 2}},
			wantForms: 1,
		},
		{
			name:      "dashboard without feed hides sync",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 0}},
			wantForms: 0,
		},
		{
			name:      "calendar picker with feed shows mobile index and desktop sync",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 2, CalView: true}, Cal: calPageView{ShowPicker: true}},
			wantForms: 2,
		},
		{
			name:      "single property calendar with feed shows sync once",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 2, CalView: true}, Cal: calPageView{ShowPicker: false}},
			wantForms: 1,
		},
		{
			name:      "calendar picker without feed hides sync",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 0, CalView: true}, Cal: calPageView{ShowPicker: true}},
			wantForms: 0,
		},
		{
			name:      "single property calendar without feed hides sync",
			lang:      "en",
			label:     "Update calendars",
			page:      dashboardPage{DashboardData: DashboardData{Lang: "en", FeedCount: 0, CalView: true}, Cal: calPageView{ShowPicker: false}},
			wantForms: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := renderDashboardForSync(t, tc.lang, tc.page)
			if strings.Contains(body, "dashboard.sync_calendars") {
				t.Fatal("raw dashboard.sync_calendars key rendered")
			}
			forms := strings.Count(body, `action="/sync"`)
			if forms != tc.wantForms {
				t.Fatalf("sync forms = %d, want %d", forms, tc.wantForms)
			}
			if tc.wantForms == 0 {
				if strings.Contains(body, `name="_csrf"`) && strings.Contains(body, "sync-cta-form") {
					t.Fatal("sync csrf form rendered without feed")
				}
				return
			}
			for _, want := range []string{`name="_csrf"`, `class="sync-cta-form"`, `name="return_to"`, tc.label} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
		})
	}
}
