package public

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func ultraGet(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	d := Deps{Getenv: func(k string) string {
		switch k {
		case "UBYHOST_ULTRA_PUBLIC", "UBYHOST_ULTRA_ENABLED", "UBYHOST_PMS_ENABLED":
			return "1"
		}
		return ""
	}, SignedIn: func(*http.Request) bool { return false }}
	rec := httptest.NewRecorder()
	UltraHandler(d)(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestUltraPageClosedByDefaultDuringPilot(t *testing.T) {
	d := Deps{Getenv: func(string) string { return "" }, SignedIn: func(*http.Request) bool { return false }}
	rec := httptest.NewRecorder()
	UltraHandler(d)(rec, httptest.NewRequest(http.MethodGet, "/ultra?lang=cs", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("closed pilot /ultra status = %d, want 404", rec.Code)
	}
}

func TestUltraPageRendersBothLanguages(t *testing.T) {
	cases := map[string]string{"cs": "od 240 Kč", "en": "from 240 CZK"}
	noCookies := regexp.MustCompile(`(?i)\bno cookies\b`)
	for lang, price := range cases {
		rec := ultraGet(t, "/ultra?lang="+lang)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", lang, rec.Code)
		}
		body := rec.Body.String()
		checks := []string{
			`<html lang="` + lang + `">`,
			`rel="canonical" href="`,
			`/ultra?lang=` + lang + `"`,
			`property="og:title"`, `property="og:description"`, `property="og:url"`,
			`property="og:locale"`, `property="og:image"`,
			`hreflang="cs"`, `hreflang="en"`,
			price, "300 " + map[string]string{"cs": "Kč", "en": "CZK"}[lang],
			"UbyHost Ultra",
		}
		for _, want := range checks {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body missing %q", lang, want)
			}
		}
		if strings.Count(body, "<h1") != 1 {
			t.Errorf("%s: want exactly one h1", lang)
		}
		if strings.ContainsAny(body, "\u2014\u2013") {
			t.Errorf("%s: em or en dash in page", lang)
		}
		if strings.Contains(body, "style=") {
			t.Errorf("%s: inline style attribute", lang)
		}
		if noCookies.MatchString(body) {
			t.Errorf("%s: forbidden copy, write 'no tracking cookies'", lang)
		}
		if strings.Contains(body, `data-theme="dark"`) || strings.Contains(body, "prefers-color-scheme") {
			t.Errorf("%s: dark mode markup on a light-only page", lang)
		}
	}
}

func TestUltraPageSetsNoTrackingCookies(t *testing.T) {
	rec := ultraGet(t, "/ultra?lang=en")
	for _, c := range rec.Result().Cookies() {
		if c.Name != langCookieName {
			t.Errorf("unexpected cookie %q on /ultra", c.Name)
		}
	}
}

func TestUltraTemplateHasNoRawColourOrInlineStyle(t *testing.T) {
	src, err := fs.ReadFile(pagesFS, "templates/pages/ultra.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).MatchString(text) {
		t.Error("raw hex colour in ultra.tmpl")
	}
	if strings.Contains(text, "style=") {
		t.Error("inline style in ultra.tmpl")
	}
	if strings.ContainsAny(text, "\u2014\u2013") {
		t.Error("em or en dash in ultra.tmpl")
	}
}

func TestUltraCatalogParityAndKeysUsed(t *testing.T) {
	cs, en := ultraCat["cs"], ultraCat["en"]
	if len(cs) == 0 || len(cs) != len(en) {
		t.Fatalf("catalog sizes cs=%d en=%d", len(cs), len(en))
	}
	for key, value := range cs {
		if _, ok := en[key]; !ok {
			t.Errorf("key %q missing in en", key)
		}
		if strings.ContainsAny(value, "\u2014\u2013") || strings.ContainsAny(en[key], "\u2014\u2013") {
			t.Errorf("dash in %q", key)
		}
	}
	src, _ := fs.ReadFile(pagesFS, "templates/pages/ultra.tmpl")
	for _, m := range regexp.MustCompile(`"(ultra\.[a-z0-9_.]+)"`).FindAllStringSubmatch(string(src), -1) {
		if _, ok := cs[m[1]]; !ok {
			t.Errorf("template key %q not in catalog_ultra.json", m[1])
		}
	}
}

func TestUltraRatesComeFromBilling(t *testing.T) {
	want := map[string][3]int{"month": {300, 260, 230}, "year": {240, 208, 183}}
	for interval, rates := range want {
		for band, amount := range rates {
			if got := ultraRate(band, interval); got != amount {
				t.Errorf("ultraRate(%d, %s) = %d, want %d", band, interval, got, amount)
			}
		}
	}
	if got := ultraRate(9, "month"); got != 230 {
		t.Errorf("band index not clamped: %d", got)
	}
}

// UBYHOST_ULTRA_PUBLIC alone does not open the page: the Ultra gate must be on too.
func TestUltraPageDarkWithoutMasterGate(t *testing.T) {
	d := Deps{Getenv: func(k string) string {
		switch k {
		case "UBYHOST_ULTRA_PUBLIC", "UBYHOST_PMS_ENABLED":
			return "1"
		}
		return ""
	}, SignedIn: func(*http.Request) bool { return false }}
	rec := httptest.NewRecorder()
	UltraHandler(d)(rec, httptest.NewRequest(http.MethodGet, "/ultra", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /ultra with the Ultra gate off = %d, want 404", rec.Code)
	}
}
