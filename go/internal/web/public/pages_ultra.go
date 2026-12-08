package public

// GET /ultra: the public landing page of UbyHost Ultra, kept apart from the
// Standard and Max compliance pricing on /cenik. Copy is catalog_ultra.json;
// the shared header, footer and privacy text still come from catalog_pages.json.

import (
	"bytes"
	_ "embed"
	"net/http"
	"text/template"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

//go:embed catalog_ultra.json
var ultraJSON []byte

var ultraCat = hostweb.Load(ultraJSON)

var ultraTmpl = template.Must(template.New("ultra.tmpl").ParseFS(pagesFS,
	append(append([]string{}, pageShared...), "templates/pages/ultra.tmpl")...))

// ultraPage prefers the Ultra copy and falls back to the shared marketing catalog.
type ultraPage struct{ *pg }

func (u ultraPage) T(key string, kv ...string) string {
	if s := ultraCat.T(u.Lang, key, params(kv)); s != key {
		return esc(s)
	}
	return u.pg.T(key, kv...)
}

// UltraRate is the monthly price in Kc per unit of a volume band (0, 1 or 2)
// on a billing interval, yearly rates spread over twelve months.
func (u ultraPage) UltraRate(band int, interval string) string {
	return kc(ultraRate(band, interval), u.Lang)
}

// ultraRate reads the marginal price of the band's first apartment from billing.Quote,
// so the page and the invoice cannot drift apart.
func ultraRate(band int, interval string) int {
	band = min(max(band, 0), 2)
	n := [3]int{1, 5, 10}[band]
	cur, _ := billing.Quote(n, "ultra", interval, false, false, 0)
	prev, _ := billing.Quote(n-1, "ultra", interval, false, false, 0)
	return billing.Monthly(cur.Total-prev.Total, interval)
}

// UltraHandler serves GET /ultra when UBYHOST_ULTRA_PUBLIC=1, and answers 404
// while Ultra is closed during the gated pilot.
func UltraHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !billing.UltraPublicEnabled(d.Getenv) {
			http.NotFound(w, r)
			return
		}
		cfg := loadConfig(d.Getenv)
		p := newPG("/ultra", resolveLang(r, d.SignedIn), cfg)
		p.Active, p.SwitchPath = "ultra", "/ultra"
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "ultra", "landing")
		var buf bytes.Buffer
		if err := ultraTmpl.ExecuteTemplate(&buf, "ultra.tmpl", ultraPage{p}); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}
