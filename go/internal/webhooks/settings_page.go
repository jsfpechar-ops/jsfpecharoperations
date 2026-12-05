package webhooks

import (
	"embed"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

//go:embed i18n.json
var webhooksI18nJSON []byte

var webhooksCatalog = hostweb.Load(webhooksI18nJSON)

//go:embed templates/*.tmpl
var webhooksTemplateFS embed.FS

var webhooksTemplates = layout.MustParse(webhooksCatalog, webhooksTemplateFS, "templates/*.tmpl")

// SettingsDeps configures the /settings/webhooks host UI routes.
type SettingsDeps struct {
	Pool       *pgxpool.Pool
	Getenv     func(string) string
	Now        func() time.Time
	Store      Store
	HTTPClient *http.Client
}

type settingsPageData struct {
	Hooks     []WebhookRecord
	NewSecret string
	Notice    string
}

func (d SettingsDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d SettingsDeps) store() Store {
	if d.Store != nil {
		return d.Store
	}
	return PGStore{Pool: d.Pool, Getenv: d.Getenv}
}

func (d SettingsDeps) login(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, err := hostweb.Login(w, r, d.Pool, d.Getenv, at)
	if err != nil {
		log.Printf("webhooks settings login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	return h, h != nil
}

func (d SettingsDeps) render(w http.ResponseWriter, r *http.Request, h *session.Host, at time.Time, data settingsPageData) {
	hooks, err := d.store().List(r.Context(), h.Workspace.ID)
	if err != nil {
		log.Printf("webhooks settings list: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	data.Hooks = hooks
	page := layout.Page{
		Title:    webhooksCatalog.T(hostweb.Lang(r), "webhooks.title", nil),
		Nav:      "settings",
		BodyKind: "settings",
		V2:       true,
	}
	if err := layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.Getenv, Now: at}, h, page, webhooksTemplates, "webhooks_settings", data); err != nil {
		log.Printf("webhooks settings render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// SettingsPageHandler handles GET /settings/webhooks.
func SettingsPageHandler(deps SettingsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.login(w, r, at)
		if !ok {
			return
		}
		deps.render(w, r, h, at, settingsPageData{})
	}
}

func splitEvents(raw string) []string {
	return strings.FieldsFunc(raw, func(c rune) bool {
		return c == ',' || c == ';' || c == ' ' || c == '\t' || c == '\n' || c == '\r'
	})
}

// SettingsActionHandler handles POST /settings/webhooks with action=create|test|delete.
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
		ctx := r.Context()
		ownerID := h.Workspace.ID
		st := deps.store()

		switch strings.ToLower(strings.TrimSpace(r.FormValue("action"))) {
		case "create":
			raw, _, err := st.Add(ctx, ownerID, r.FormValue("url"), splitEvents(r.FormValue("events")), at)
			switch {
			case errors.Is(err, ErrInvalidTarget), errors.Is(err, ErrInvalidEvent):
				deps.render(w, r, h, at, settingsPageData{Notice: "webhooks.notice.invalid"})
			case errors.Is(err, ErrLimitReached):
				deps.render(w, r, h, at, settingsPageData{Notice: "webhooks.notice.limit"})
			case err != nil:
				log.Printf("webhooks create: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			default:
				// The signing secret is rendered once here and never stored in plaintext.
				deps.render(w, r, h, at, settingsPageData{NewSecret: raw, Notice: "webhooks.notice.created"})
			}
		case "test":
			id := strings.TrimSpace(r.FormValue("id"))
			notice := "webhooks.notice.test_failed"
			recs, err := st.List(ctx, ownerID)
			if err != nil {
				log.Printf("webhooks test list: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			for _, rec := range recs {
				if rec.ID != id {
					continue
				}
				secret, err := st.DecryptSecret(rec, at)
				if err != nil {
					log.Printf("webhooks test decrypt: %v", err)
					break
				}
				ev := EventPayload{
					DeliveryID:  "test_" + id + "_" + strconv.FormatInt(at.Unix(), 10),
					EventType:   "webhook.test",
					OwnerUserID: ownerID,
					OccurredAt:  utcStamp(at),
					Data:        map[string]any{"ping": true, "webhook_id": id},
				}
				status, deliverErr := Deliver(ctx, deps.HTTPClient, rec.URL, secret, ev, at)
				msg := ""
				if deliverErr != nil {
					msg = deliverErr.Error()
				}
				if recErr := st.RecordDelivery(ctx, ownerID, id, status, msg, at); recErr != nil {
					log.Printf("webhooks test record: %v", recErr)
				}
				if deliverErr == nil {
					notice = "webhooks.notice.test_ok"
				}
				break
			}
			deps.render(w, r, h, at, settingsPageData{Notice: notice})
		case "delete":
			err := st.Delete(ctx, ownerID, strings.TrimSpace(r.FormValue("id")), at)
			if err != nil && !errors.Is(err, ErrNotFound) {
				log.Printf("webhooks delete: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			http.Redirect(w, r, "/settings/webhooks", http.StatusSeeOther)
		default:
			http.Redirect(w, r, "/settings/webhooks", http.StatusSeeOther)
		}
	}
}
