package public

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"text/template"
)

var landingTmpl = template.Must(template.New("landing.tmpl").ParseFS(pagesFS,
	append(append([]string{}, pageShared...), "templates/pages/landing.tmpl")...))

type landingData struct {
	*pg
	Weekdays []string
	DemoDays []string // 1..21, the demo calendar's day numbers
}

// ServeLanding renders the public landing page (landing.html) at GET /.
func ServeLanding(w http.ResponseWriter, r *http.Request, d Deps) {
	cfg := loadConfig(d.Getenv)
	lang := resolveLang(r, d.SignedIn)
	p := newPG("/", lang, cfg)
	p.Active, p.SwitchPath = "home", "/"
	p.headLinks(r)
	p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "landing", "home")
	data := landingData{pg: p}
	data.Weekdays = strings.Split(pcat.Strings.T(lang, "landing.demo.weekdays", nil), ",")
	for day := 1; day <= 21; day++ {
		data.DemoDays = append(data.DemoDays, strconv.Itoa(day))
	}
	var buf bytes.Buffer
	if err := landingTmpl.ExecuteTemplate(&buf, "landing.tmpl", data); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	pageFinish(w, r, cfg, buf.Bytes())
}
