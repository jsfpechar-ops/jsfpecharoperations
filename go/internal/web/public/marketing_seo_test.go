package public

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testMarketingDeps(signupOn bool) Deps {
	env := map[string]string{
		"UBYHOST_PUBLIC_BASE_URL": "https://ubyhost.com",
		"UBYHOST_SECRET_KEY":      "public-legal-golden-secret-not-real-0123",
	}
	if signupOn {
		env["UBYHOST_SIGNUP_ENABLED"] = "1"
	}
	return Deps{Getenv: func(k string) string { return env[k] }}
}

func TestMarketingPagesSignupCTAsAndSEO(t *testing.T) {
	mux := pagesMux(testMarketingDeps(true))
	paths := []string{
		"/",
		"/?lang=en",
		"/jak-to-funguje",
		"/jak-to-funguje?lang=en",
		"/cenik",
		"/cenik?lang=en",
		"/pruvodce",
		"/pruvodce?cat=ubyport&lang=cs",
		"/pruvodce?lang=en",
		"/airbnb-ubyport",
		"/airbnb-ubyport?lang=en",
		"/booking-ubyport",
		"/booking-ubyport?lang=en",
		"/srovnani",
		"/srovnani?lang=en",
		"/nastroje/kalkulacka-lhuty-ubyport",
		"/nastroje/kalkulacka-lhuty-ubyport?lang=en&checkin=2026-12-04",
		"/nastroje/kalkulacka-poplatku-z-pobytu",
		"/nastroje/kalkulacka-poplatku-z-pobytu?lang=en&city=brno&nights=4&adults=2&exempt=1",
	}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", p, rec.Code)
			}
			body := rec.Body.String()
			for _, want := range []string{
				`/static/marketing.css?v=20261201-seo2`,
				`https://ubyhost.com/static/og-ubyhost.png?v=20261201-seo1`,
				`name="twitter:card" content="summary_large_image"`,
				`application/ld+json`,
				`data-analytics-event="signup_start"`,
				`/signup?lang=`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("GET %s: missing %q", p, want)
				}
			}
			if strings.Contains(body, " — ") || strings.Contains(body, "— ") {
				t.Errorf("GET %s: contains forbidden em-dash punctuation", p)
			}
			lower := strings.ToLower(body)
			if strings.Contains(lower, "no cookies") || strings.Contains(lower, "bez cookies") {
				t.Errorf("GET %s: contains forbidden 'no cookies' phrase", p)
			}
		})
	}
}

func TestAllRichGuidesRenderBilingualAndValid(t *testing.T) {
	slugs := RichGuideSlugs()
	if len(slugs) != 15 {
		t.Fatalf("expected 15 rich guides, got %d", len(slugs))
	}
	seenDates := map[string]string{}
	prevDate := "9999-99-99"
	for _, slug := range slugs {
		d := RichGuideUpdated(slug)
		if d == "" {
			t.Fatalf("guide %s missing updated date", slug)
		}
		if other, dup := seenDates[d]; dup {
			t.Errorf("guides %s and %s share identical date %s", other, slug, d)
		}
		seenDates[d] = slug
		if d > prevDate {
			t.Errorf("guides not sorted newest-first: %s (%s) after %s", slug, d, prevDate)
		}
		prevDate = d
	}

	mux := pagesMux(testMarketingDeps(true))
	for _, slug := range slugs {
		for _, lang := range []string{"cs", "en"} {
			url := "/pruvodce/" + slug + "?lang=" + lang
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", url, rec.Code)
			}
			body := rec.Body.String()
			for _, want := range []string{
				`<html lang="` + lang + `">`,
				`"@type": "Article"`,
				`"@type": "BreadcrumbList"`,
				`"@type": "FAQPage"`,
				`class="mkt-toc"`,
				`class="mkt-inline-cta"`,
				`data-analytics-event="signup_start"`,
				`/signup?lang=`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("GET %s: missing %q", url, want)
				}
			}
			if strings.Contains(body, " — ") || strings.Contains(body, "— ") {
				t.Errorf("GET %s: contains forbidden em-dash punctuation", url)
			}
		}
	}
}

func TestDeadlineCalculatorArithmeticAndWeekendShift(t *testing.T) {
	mux := pagesMux(testMarketingDeps(true))
	// Friday 2026-12-04 -> working days: Fri (1), Mon (2), Tue 2026-12-08 (3).
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nastroje/kalkulacka-lhuty-ubyport?lang=cs&checkin=2026-12-04", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "8. prosince 2026") {
		t.Errorf("expected 8. prosince 2026 deadline for Fri 4. 12. 2026")
	}
	// Saturday 2026-12-05 -> shifts to Mon (1), Tue (2), Wed 2026-12-09 (3).
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/nastroje/kalkulacka-lhuty-ubyport?lang=en&checkin=2026-12-05", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("status %d", rec2.Code)
	}
	body2 := rec2.Body.String()
	if !strings.Contains(body2, "is-weekend") || !strings.Contains(body2, "9 December 2026") {
		t.Errorf("expected weekend shift to 9 December 2026 for Sat 5 Dec 2026")
	}
}

func TestStayFeeCalculatorArithmeticAndCap(t *testing.T) {
	mux := pagesMux(testMarketingDeps(true))
	// Prague 50 CZK * 2 adults * 3 nights = 300 Kč
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nastroje/kalkulacka-poplatku-z-pobytu?lang=cs&city=praha&nights=3&adults=2&exempt=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "300") {
		t.Errorf("expected 300 Kč total for Prague 2 adults x 3 nights")
	}
	// Brno 40 CZK * 1 adult * min(70, 60) nights = 2,400 CZK (statutory 60-night cap)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/nastroje/kalkulacka-poplatku-z-pobytu?lang=en&city=brno&nights=70&adults=1&exempt=0", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("status %d", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "2,400") {
		t.Errorf("expected 2,400 CZK capped at 60 nights for Brno 70 nights")
	}
}

func TestSitemapIncludesGuidesWithLastmodAndExcludesLogin(t *testing.T) {
	xml := SitemapXML(func(k string) string {
		if k == "UBYHOST_PUBLIC_BASE_URL" {
			return "https://ubyhost.com"
		}
		return ""
	}, nil)
	if strings.Contains(xml, "https://ubyhost.com/login") {
		t.Errorf("sitemap should not include /login")
	}
	for _, want := range []string{
		"https://ubyhost.com/pruvodce?lang=cs",
		"https://ubyhost.com/airbnb-ubyport?lang=cs",
		"https://ubyhost.com/booking-ubyport?lang=cs",
		"https://ubyhost.com/srovnani?lang=cs",
		"https://ubyhost.com/nastroje/kalkulacka-lhuty-ubyport?lang=cs",
		"https://ubyhost.com/nastroje/kalkulacka-poplatku-z-pobytu?lang=cs",
		"https://ubyhost.com/pruvodce/eturista-pro-airbnb-a-ubytovatele?lang=cs",
		"https://ubyhost.com/pruvodce/dac7-dane-airbnb-booking-cr?lang=en",
		"<lastmod>2026-11-27</lastmod>",
		"<lastmod>2026-11-19</lastmod>",
		"<lastmod>2026-10-02</lastmod>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("sitemap missing %q", want)
		}
	}
}
