package briefing

import (
	"embed"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed i18n.json
var morningBriefI18nJSON []byte

var morningBriefCatalog = hostweb.Load(morningBriefI18nJSON)

//go:embed templates/*.tmpl
var morningBriefTemplateFS embed.FS

var morningBriefTemplates = layout.MustParse(morningBriefCatalog, morningBriefTemplateFS, "templates/*.tmpl")

// SettingsDeps configures the /settings/morning-brief host UI routes.
type SettingsDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
}

type settingsPageData struct {
	OptedIn      bool
	Saved        bool
	HasPreview   bool
	Headline     string
	ArrivalCount int
	OpenCount    int
	ZeroTouch    string
}

func (d SettingsDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d SettingsDeps) login(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, err := hostweb.Login(w, r, d.Pool, d.Getenv, at)
	if err != nil {
		log.Printf("morning brief settings login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	return h, h != nil
}

func (d SettingsDeps) render(w http.ResponseWriter, r *http.Request, h *session.Host, at time.Time, data settingsPageData) {
	page := layout.Page{
		Title:    morningBriefCatalog.T(hostweb.Lang(r), "morning_brief.title", nil),
		Nav:      "settings",
		BodyKind: "settings",
		V2:       true,
	}
	if err := layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.Getenv, Now: at}, h, page, morningBriefTemplates, "morning_brief_settings", data); err != nil {
		log.Printf("morning brief settings render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

func (d SettingsDeps) previewData(r *http.Request, ownerID int64, at time.Time) settingsPageData {
	brief, err := BuildDailyBriefing(r.Context(), d.Pool, ownerID, at)
	if err != nil {
		log.Printf("morning brief preview: %v", err)
		return settingsPageData{}
	}
	headline := brief.HeadlineCS
	if isEnglish(hostweb.Lang(r)) {
		headline = brief.HeadlineEN
	}
	return settingsPageData{
		HasPreview:   true,
		Headline:     headline,
		ArrivalCount: len(brief.ArrivalsNext48h),
		OpenCount:    brief.OpenExceptionCount,
		ZeroTouch:    fmt.Sprintf("%.0f %%", brief.ZeroTouchRatePct),
	}
}

// SettingsPageHandler handles GET /settings/morning-brief.
func SettingsPageHandler(deps SettingsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.login(w, r, at)
		if !ok {
			return
		}
		ownerID := h.Workspace.ID
		optedIn, err := IsOptedIn(r.Context(), deps.Pool, ownerID)
		if err != nil {
			log.Printf("morning brief settings read: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		data := deps.previewData(r, ownerID, at)
		data.OptedIn = optedIn
		data.Saved = r.URL.Query().Get("saved") == "1"
		deps.render(w, r, h, at, data)
	}
}

// SettingsActionHandler handles POST /settings/morning-brief.
func SettingsActionHandler(deps SettingsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		if !hostweb.CSRF(w, r, deps.Getenv, at) {
			return
		}
		h, ok := deps.login(w, r, at)
		if !ok {
			return
		}
		enabled := r.FormValue("enabled") == "1"
		if err := SetOptIn(r.Context(), deps.Pool, h.Workspace.ID, enabled, h.Account.Username, at); err != nil {
			log.Printf("morning brief settings save: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/settings/morning-brief?saved=1", http.StatusSeeOther)
	}
}
