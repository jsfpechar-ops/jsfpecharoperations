package mcp

import (
	"embed"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

//go:embed i18n.json
var mcpI18nJSON []byte

var mcpCatalog = hostweb.Load(mcpI18nJSON)

//go:embed templates/*.tmpl
var mcpTemplateFS embed.FS

var mcpTemplates = layout.MustParse(mcpCatalog, mcpTemplateFS, "templates/*.tmpl")

// SettingsDeps configures the /settings/mcp host UI routes.
type SettingsDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
	Tokens TokenStore
}

type settingsPageData struct {
	MCPEnabled    bool
	OwnerAllowed  bool
	Token         *TokenRecord
	NewToken      string
	ConfigSnippet string
}

func clientConfigSnippet(getenv func(string) string, tokenValue string) string {
	if tokenValue == "" {
		tokenValue = "YOUR_UBYHOST_MCP_TOKEN"
	}
	endpoint := hostweb.PublicBase(getenv) + "/mcp"
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"ubyhost": map[string]any{
				"url": endpoint,
				"headers": map[string]string{
					"Authorization": "Bearer " + tokenValue,
				},
			},
		},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	return string(raw)
}

func (d SettingsDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d SettingsDeps) store() TokenStore {
	if d.Tokens != nil {
		return d.Tokens
	}
	return PGTokenStore{Pool: d.Pool}
}

func (d SettingsDeps) renderSettings(w http.ResponseWriter, r *http.Request, newToken string) {
	at := d.now()
	h, err := hostweb.Login(w, r, d.Pool, d.Getenv, at)
	if err != nil {
		log.Printf("mcp settings login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if h == nil {
		return
	}

	ctx := r.Context()
	ownerID := h.Workspace.ID
	mcpOn := Enabled(d.Getenv)
	allowed := false
	if mcpOn {
		allowed, err = OwnerAllowed(ctx, d.Pool, d.Getenv, ownerID)
		if err != nil {
			log.Printf("mcp settings owner allowed: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
	}

	var rec *TokenRecord
	if mcpOn && allowed {
		rec, err = d.store().GetToken(ctx, ownerID)
		if err != nil {
			log.Printf("mcp settings get token: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
	}

	data := settingsPageData{
		MCPEnabled:    mcpOn,
		OwnerAllowed:  allowed,
		Token:         rec,
		NewToken:      newToken,
		ConfigSnippet: clientConfigSnippet(d.Getenv, newToken),
	}
	page := layout.Page{
		Title:    mcpCatalog.T(hostweb.Lang(r), "mcp.title", nil),
		Nav:      "settings",
		BodyKind: "settings",
		V2:       true,
	}
	if err := layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.Getenv, Now: at}, h, page, mcpTemplates, "mcp_settings", data); err != nil {
		log.Printf("mcp settings render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// SettingsPageHandler handles GET /settings/mcp.
func SettingsPageHandler(deps SettingsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		deps.renderSettings(w, r, "")
	}
}

// SettingsTokenHandler handles POST /settings/mcp/token (generate / rotate / revoke).
func SettingsTokenHandler(deps SettingsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		if !hostweb.CSRF(w, r, deps.Getenv, at) {
			return
		}
		h, err := hostweb.Login(w, r, deps.Pool, deps.Getenv, at)
		if err != nil {
			log.Printf("mcp token login: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if h == nil {
			return
		}
		if !Enabled(deps.Getenv) {
			http.Redirect(w, r, "/settings/mcp", http.StatusSeeOther)
			return
		}
		ownerID := h.Workspace.ID
		allowed, err := OwnerAllowed(r.Context(), deps.Pool, deps.Getenv, ownerID)
		if err != nil {
			log.Printf("mcp token owner allowed: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if !allowed {
			http.Redirect(w, r, "/predplatne", http.StatusSeeOther)
			return
		}

		action := strings.ToLower(strings.TrimSpace(r.FormValue("action")))
		switch action {
		case "revoke":
			if err := RevokeTokenWithStore(r.Context(), deps.store(), ownerID, at); err != nil {
				log.Printf("mcp token revoke: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			http.Redirect(w, r, "/settings/mcp", http.StatusSeeOther)
			return
		case "generate", "":
			raw, _, err := GenerateTokenWithStore(r.Context(), deps.store(), ownerID, at)
			if err != nil {
				log.Printf("mcp token generate: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			// Render the newly generated token ONCE in the response; it is never stored in plaintext.
			deps.renderSettings(w, r, raw)
			return
		default:
			http.Redirect(w, r, "/settings/mcp", http.StatusSeeOther)
		}
	}
}
