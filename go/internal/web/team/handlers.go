// Package team serves /team: workspace members, invites and property-scoped roles for Ultra accounts.
package team

import (
	"context"
	"embed"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	teamcore "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

//go:embed i18n.json
var teamI18nJSON []byte

var teamCatalog = hostweb.Load(teamI18nJSON)

//go:embed templates/*.tmpl
var teamTemplateFS embed.FS

var teamTemplates = layout.MustParse(teamCatalog, teamTemplateFS, "templates/*.tmpl")

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// CSRFCheck validates the _csrf form field. It writes the rejection itself and returns false.
type CSRFCheck func(w http.ResponseWriter, r *http.Request, at time.Time) bool

// RenderFunc renders the team page. Tests replace it to inspect the data.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData) error

// TeamDeps wires the team routes. Nil optional fields fall back to production code.
type TeamDeps struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
	Login  LoginFunc
	CSRF   CSRFCheck
	Render RenderFunc
}

type aptOption struct {
	ID      int64
	Name    string
	Checked bool
}

type roleOption struct {
	Value    string
	LabelKey string
}

type memberView struct {
	Email          string
	DisplayName    string
	Role           string
	RoleLabelKey   string
	StatusLabelKey string
	Apartments     []aptOption
	RolePath       string
	RevokePath     string
}

type pageData struct {
	Notice      string
	IsOwner     bool
	InviteLink  string
	Members     []memberView
	Apartments  []aptOption
	Roles       []roleOption
	Accept      bool
	AcceptToken string
}

var assignableRoles = []roleOption{
	{Value: teamcore.RoleManager, LabelKey: "team.role.manager"},
	{Value: teamcore.RoleReception, LabelKey: "team.role.reception"},
	{Value: teamcore.RoleCleaner, LabelKey: "team.role.cleaner"},
	{Value: teamcore.RoleReadOnly, LabelKey: "team.role.read_only"},
}

var noticeKeys = map[string]string{
	"invited": "team.notice.invited",
	"updated": "team.notice.updated",
	"revoked": "team.notice.revoked",
	"invalid": "team.notice.invalid",
	"exists":  "team.notice.exists",
}

func (d TeamDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d TeamDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d TeamDeps) store() *teamcore.PGStore {
	return &teamcore.PGStore{Pool: d.Pool}
}

func (d TeamDeps) signIn(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	var h *session.Host
	var err error
	if d.Login != nil {
		h, err = d.Login(w, r, at)
	} else {
		h, err = hostweb.Login(w, r, d.Pool, d.getenv, at)
	}
	if err != nil {
		log.Printf("team login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	return h, h != nil
}

func (d TeamDeps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	return hostweb.CSRF(w, r, d.getenv, at)
}

// scope runs the login and capability checks. Anyone without HasPMS gets a plain 404.
func (d TeamDeps) scope(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, ok := d.signIn(w, r, at)
	if !ok {
		return nil, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if !billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv).HasPMS {
		http.NotFound(w, r)
		return nil, false
	}
	return h, true
}

// manage is scope plus CSRF plus the owner-only rule for every mutation.
func (d TeamDeps) manage(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, ok := d.scope(w, r, at)
	if !ok {
		return nil, false
	}
	if !d.csrfOK(w, r, at) {
		return nil, false
	}
	if h.Account.ID != h.Workspace.ID {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

func loadApartments(ctx context.Context, pool *pgxpool.Pool, owner int64) ([]aptOption, error) {
	rows, err := pool.Query(ctx, `SELECT id, COALESCE(internal_name, '') FROM apartment
		WHERE owner_user_id = $1 AND active = 1 ORDER BY id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []aptOption{}
	for rows.Next() {
		var a aptOption
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func withScope(apts []aptOption, ids []int64) []aptOption {
	out := make([]aptOption, len(apts))
	for i, a := range apts {
		out[i] = a
		out[i].Checked = false
		for _, id := range ids {
			if id == a.ID {
				out[i].Checked = true
			}
		}
	}
	return out
}

func (d TeamDeps) loadPage(ctx context.Context, h *session.Host, r *http.Request) (pageData, error) {
	owner := h.Workspace.ID
	members, err := d.store().ListMembers(ctx, owner)
	if err != nil {
		return pageData{}, err
	}
	apts, err := loadApartments(ctx, d.Pool, owner)
	if err != nil {
		return pageData{}, err
	}
	data := pageData{
		IsOwner:    h.Account.ID == owner,
		Apartments: withScope(apts, nil),
		Roles:      assignableRoles,
	}
	if key, ok := noticeKeys[r.URL.Query().Get("notice")]; ok {
		data.Notice = key
	}
	if tok := r.URL.Query().Get("invite_token"); data.IsOwner && tokenRe.MatchString(tok) {
		base := strings.TrimRight(d.getenv("UBYHOST_PUBLIC_BASE_URL"), "/")
		data.InviteLink = base + "/team/accept/" + url.PathEscape(tok)
	}
	for _, m := range members {
		if m.Status == "revoked" {
			continue
		}
		view := memberView{
			Email:          m.Email,
			DisplayName:    m.DisplayName,
			Role:           m.Role,
			RoleLabelKey:   "team.role." + m.Role,
			StatusLabelKey: "team.status." + m.Status,
			Apartments:     withScope(apts, m.ApartmentIDs),
			RolePath:       "/team/members/" + strconv.FormatInt(m.ID, 10) + "/role",
			RevokePath:     "/team/members/" + strconv.FormatInt(m.ID, 10) + "/revoke",
		}
		data.Members = append(data.Members, view)
	}
	return data, nil
}

func (d TeamDeps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData, at time.Time) {
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data)
	} else {
		titleKey := "team.title"
		if data.Accept {
			titleKey = "team.accept.title"
		}
		page := layout.Page{
			Title:    teamCatalog.T(hostweb.Lang(r), titleKey, nil),
			Nav:      "settings",
			BodyKind: "settings",
			V2:       true,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, teamTemplates, "team", data)
	}
	if err != nil {
		log.Printf("team render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

func formIDs(r *http.Request) ([]int64, bool) {
	if err := r.ParseForm(); err != nil {
		return nil, false
	}
	ids := []int64{}
	for _, raw := range r.PostForm["apt_ids"] {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func memberID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	return id, err == nil && id > 0
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// TeamPageHandler serves GET /team.
func (d TeamDeps) TeamPageHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.scope(w, r, at)
	if !ok {
		return
	}
	data, err := d.loadPage(r.Context(), h, r)
	if err != nil {
		log.Printf("team page: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	d.respond(w, r, h, data, at)
}

// TeamInviteHandler serves POST /team/invite.
func (d TeamDeps) TeamInviteHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.manage(w, r, at)
	if !ok {
		return
	}
	ids, ok := formIDs(r)
	if !ok {
		redirect(w, r, "/team?notice=invalid")
		return
	}
	_, raw, err := d.store().Invite(r.Context(), h.Workspace.ID, h.Account.ID, h.Account.Username,
		r.PostFormValue("email"), r.PostFormValue("display_name"), r.PostFormValue("role"), ids, at)
	switch {
	case err == nil:
		redirect(w, r, "/team?notice=invited&invite_token="+url.QueryEscape(raw))
	case errors.Is(err, teamcore.ErrMemberExists):
		redirect(w, r, "/team?notice=exists")
	case errors.Is(err, teamcore.ErrInvalidRole), errors.Is(err, teamcore.ErrInvalidEmail), errors.Is(err, teamcore.ErrApartmentNotOwned):
		redirect(w, r, "/team?notice=invalid")
	default:
		log.Printf("team invite: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// TeamRoleHandler serves POST /team/{id}/role.
func (d TeamDeps) TeamRoleHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.manage(w, r, at)
	if !ok {
		return
	}
	id, ok := memberID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ids, ok := formIDs(r)
	if !ok {
		redirect(w, r, "/team?notice=invalid")
		return
	}
	err := d.store().UpdateRoleAndScopeByActor(r.Context(), h.Workspace.ID, id, r.PostFormValue("role"), ids, h.Account.ID, h.Account.Username, at)
	switch {
	case err == nil:
		redirect(w, r, "/team?notice=updated")
	case errors.Is(err, teamcore.ErrMemberNotFound):
		http.NotFound(w, r)
	case errors.Is(err, teamcore.ErrInvalidRole), errors.Is(err, teamcore.ErrApartmentNotOwned):
		redirect(w, r, "/team?notice=invalid")
	default:
		log.Printf("team role: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// TeamRevokeHandler serves POST /team/{id}/revoke.
func (d TeamDeps) TeamRevokeHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.manage(w, r, at)
	if !ok {
		return
	}
	id, ok := memberID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	found, err := d.store().RevokeByActor(r.Context(), h.Workspace.ID, id, h.Account.ID, h.Account.Username, at)
	switch {
	case err != nil:
		log.Printf("team revoke: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	case !found:
		http.NotFound(w, r)
	default:
		redirect(w, r, "/team?notice=revoked")
	}
}

// TeamAcceptPageHandler serves GET /team/accept/{token}. It needs a signed-in account only.
func (d TeamDeps) TeamAcceptPageHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.signIn(w, r, at)
	if !ok {
		return
	}
	token := r.PathValue("token")
	if !tokenRe.MatchString(token) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	d.respond(w, r, h, pageData{Accept: true, AcceptToken: token}, at)
}

// TeamAcceptPostHandler serves POST /team/accept/{token}.
func (d TeamDeps) TeamAcceptPostHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.signIn(w, r, at)
	if !ok {
		return
	}
	if !d.csrfOK(w, r, at) {
		return
	}
	token := r.PathValue("token")
	if !tokenRe.MatchString(token) {
		http.NotFound(w, r)
		return
	}
	_, err := d.store().AcceptInvite(r.Context(), token, h.Account.ID, h.Account.Username, at)
	switch {
	case err == nil:
		if h.Delegated && !h.Impersonating {
			redirect(w, r, hostweb.DelegatedLandingPath(h.RoleOrOwner()))
		} else {
			redirect(w, r, "/")
		}
	case errors.Is(err, teamcore.ErrInviteWrongAccount):
		http.Error(w, "Forbidden", http.StatusForbidden)
	case errors.Is(err, teamcore.ErrInviteInvalid), errors.Is(err, teamcore.ErrInviteExpired), errors.Is(err, teamcore.ErrMemberExists):
		http.NotFound(w, r)
	default:
		log.Printf("team accept: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// TeamSwitchHandler serves POST /team/switch so an accepted team member can
// enter an owner's workspace (or return to their own with workspace_id=0).
// Preserves admin impersonation rules and re-verifies active membership before
// issuing the updated signed session cookie.
func (d TeamDeps) TeamSwitchHandler(w http.ResponseWriter, r *http.Request) {
	at := d.now()
	h, ok := d.signIn(w, r, at)
	if !ok || !d.csrfOK(w, r, at) {
		return
	}
	if !billing.PMSEnabled(d.getenv) {
		http.NotFound(w, r)
		return
	}
	if h.Impersonating {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	rawWS := strings.TrimSpace(r.PostFormValue("workspace_id"))
	var targetWS int64
	if rawWS != "" && rawWS != "0" {
		parsed, err := strconv.ParseInt(rawWS, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		targetWS = parsed
	}
	landing := "/"
	if targetWS != 0 && targetWS != h.Account.ID {
		role, _, _, err := d.store().ActorRole(r.Context(), targetWS, h.Account.ID)
		if errors.Is(err, teamcore.ErrNotMember) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if err != nil {
			log.Printf("team switch membership: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		var wsUser, wsPlan, wsStatus, wsTrialEnds string
		if err := d.Pool.QueryRow(r.Context(), `SELECT u.username, COALESCE(b.plan, ''), COALESCE(b.status, ''), COALESCE(b.trial_ends_at, '')
			FROM user_account u LEFT JOIN billing_account b ON b.owner_user_id = u.id
			WHERE u.id = $1 AND u.active = 1`, targetWS).Scan(&wsUser, &wsPlan, &wsStatus, &wsTrialEnds); err != nil ||
			!workspaceHasPMS(wsPlan, wsStatus, wsTrialEnds, wsUser, at, d.getenv) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		landing = hostweb.DelegatedLandingPath(role)
	}
	secret, err := secure.LoadSecret(d.getenv)
	if err != nil {
		log.Printf("team switch secret: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	payload := map[string]any{}
	for k, v := range h.Payload {
		payload[k] = v
	}
	payload["uid"] = h.Account.ID
	payload["sv"] = h.Account.SessionVersion
	if _, hasIAT := payload["iat"]; !hasIAT {
		payload["iat"] = at.Unix()
	}
	if targetWS == 0 || targetWS == h.Account.ID {
		delete(payload, "ws")
	} else {
		payload["ws"] = targetWS
	}
	signed := session.Sign(secret, payload, at)
	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    signed,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   d.getenv("UBYHOST_SECURE_COOKIES") == "1",
	})
	redirect(w, r, landing)
}
