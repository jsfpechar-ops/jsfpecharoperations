package team

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	teamcore "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

var testNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

var rawColorRe = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

var tmplKeyRe = regexp.MustCompile(`\{\{t "([a-z_.]+)"`)

func testEnv(key string) string {
	switch key {
	case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
		return "1"
	case "UBYHOST_PUBLIC_BASE_URL":
		return "https://ubyhost.example"
	case "UBYHOST_SECRET_KEY":
		return "test-secret-key-0123456789abcdef0123456789abcdef"
	}
	return ""
}

type fakeLogin struct{ h *session.Host }

func (f *fakeLogin) login(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	return f.h, nil
}

func fakeCSRF(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if r.PostFormValue("_csrf") != "ok" {
		http.Error(w, "csrf", http.StatusForbidden)
		return false
	}
	return true
}

func ultraHost(acct, ws int64, email string) *session.Host {
	return &session.Host{
		Account:          session.Account{ID: acct, Username: email, Role: "host"},
		Workspace:        session.Account{ID: ws, Username: email, Role: "host"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
	}
}

func deps(pool *pgxpool.Pool, f *fakeLogin, seen *pageData) TeamDeps {
	return TeamDeps{
		Pool:   pool,
		Getenv: testEnv,
		Now:    func() time.Time { return testNow },
		Login:  f.login,
		CSRF:   fakeCSRF,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
			if seen != nil {
				*seen = data
			}
			w.WriteHeader(http.StatusOK)
			return nil
		},
	}
}

func send(h http.HandlerFunc, method, target string, form url.Values, path map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range path {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func mkUser(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, name,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func mkApt(t *testing.T, pool *pgxpool.Pool, owner int64, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin,
		 uby_idub, uby_ws_user, uby_ws_password_enc, stay_fee_rate_czk, stay_fee_collect, lock_provider, lock_id, created_at)
		 VALUES ($1, $2, 1, $3, '111111', 'IDUB-' || $3, 'u', 'p', 50, 0, 'ttlock', 'lock-' || $3, '2026-01-01T00:00:00Z')
		 RETURNING id`, owner, name, fmt.Sprintf("tok-%s-%d", name, owner),
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func memberRowID(t *testing.T, pool *pgxpool.Pool, owner int64) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`SELECT id FROM workspace_member WHERE owner_user_id = $1 ORDER BY id DESC LIMIT 1`, owner,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTeamNonUltraIsNotFound(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	f := &fakeLogin{h: &session.Host{
		Account:          session.Account{ID: owner, Username: "owner@example.com"},
		Workspace:        session.Account{ID: owner, Username: "owner@example.com"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "standard", Status: "active"},
	}}
	d := deps(pool, f, nil)
	if rec := send(d.TeamPageHandler, http.MethodGet, "/team", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /team status %d, want 404", rec.Code)
	}
	if rec := send(d.TeamInviteHandler, http.MethodPost, "/team/invite", url.Values{"_csrf": {"ok"}}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("POST invite status %d, want 404", rec.Code)
	}
}

func TestTeamCSRFAndOwnerOnly(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner := mkUser(t, pool, "owner@example.com")
	member := mkUser(t, pool, "member@example.com")
	apt := mkApt(t, pool, owner, "A")
	f := &fakeLogin{h: ultraHost(owner, owner, "owner@example.com")}
	d := deps(pool, f, nil)

	if rec := send(d.TeamInviteHandler, http.MethodPost, "/team/invite", url.Values{"email": {"x@example.com"}, "role": {"reception"}}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("invite without CSRF status %d, want 403", rec.Code)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_member WHERE owner_user_id = $1`, owner).Scan(&n); err != nil || n != 0 {
		t.Fatalf("CSRF rejection still wrote %d rows (%v)", n, err)
	}

	if rec := send(d.TeamInviteHandler, http.MethodPost, "/team/invite", url.Values{"_csrf": {"ok"}, "email": {"m@example.com"}, "role": {"manager"}, "apt_ids": {strconv.FormatInt(apt, 10)}}, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("owner invite status %d", rec.Code)
	}
	id := strconv.FormatInt(memberRowID(t, pool, owner), 10)

	f.h = &session.Host{
		Account:          session.Account{ID: member, Username: "member@example.com", Role: "host"},
		Workspace:        session.Account{ID: owner, Username: "owner@example.com", Role: "host"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
	}
	form := url.Values{"_csrf": {"ok"}, "role": {"cleaner"}}
	if rec := send(d.TeamInviteHandler, http.MethodPost, "/team/invite", form, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("manager invite status %d, want 403", rec.Code)
	}
	if rec := send(d.TeamRoleHandler, http.MethodPost, "/team/"+id+"/role", form, map[string]string{"id": id}); rec.Code != http.StatusForbidden {
		t.Fatalf("manager role status %d, want 403", rec.Code)
	}
	if rec := send(d.TeamRevokeHandler, http.MethodPost, "/team/"+id+"/revoke", url.Values{"_csrf": {"ok"}}, map[string]string{"id": id}); rec.Code != http.StatusForbidden {
		t.Fatalf("manager revoke status %d, want 403", rec.Code)
	}
}

func TestTeamLifecycleAndTenantIsolationPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	owner := mkUser(t, pool, "owner@example.com")
	member := mkUser(t, pool, "member@example.com")
	other := mkUser(t, pool, "other@example.com")
	apt := mkApt(t, pool, owner, "A")
	otherApt := mkApt(t, pool, other, "B")
	f := &fakeLogin{h: ultraHost(owner, owner, "owner@example.com")}
	var seen pageData
	d := deps(pool, f, &seen)

	rec := send(d.TeamInviteHandler, http.MethodPost, "/team/invite", url.Values{
		"_csrf": {"ok"}, "email": {"  Member@Example.COM "}, "display_name": {"Recepce"},
		"role": {"reception"}, "apt_ids": {strconv.FormatInt(apt, 10)},
	}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("invite status %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	tok := loc.Query().Get("invite_token")
	if loc.Path != "/team" || loc.Query().Get("notice") != "invited" || !tokenRe.MatchString(tok) {
		t.Fatalf("invite redirect %q", rec.Header().Get("Location"))
	}
	var hash string
	if err := pool.QueryRow(ctx, `SELECT invite_token_hash FROM workspace_member WHERE owner_user_id = $1`, owner).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == tok || hash != teamcore.HashToken(tok) {
		t.Fatal("invite token must be stored only as its hash")
	}

	if rec := send(d.TeamPageHandler, http.MethodGet, "/team?notice=invited&invite_token="+tok, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("team page status %d", rec.Code)
	}
	if seen.InviteLink != "https://ubyhost.example/team/accept/"+tok || seen.Notice != "team.notice.invited" {
		t.Fatalf("invite banner data %+v", seen)
	}

	f.h = &session.Host{
		Account:   session.Account{ID: member, Username: "member@example.com", Role: "host"},
		Workspace: session.Account{ID: member, Username: "member@example.com", Role: "host"},
	}
	acceptForm := url.Values{"_csrf": {"ok"}}
	rec = send(d.TeamAcceptPostHandler, http.MethodPost, "/team/accept/"+tok, acceptForm, map[string]string{"token": tok})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("accept status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := send(d.TeamAcceptPostHandler, http.MethodPost, "/team/accept/"+tok, acceptForm, map[string]string{"token": tok}); rec.Code != http.StatusNotFound {
		t.Fatalf("second accept status %d, want 404", rec.Code)
	}
	var memberUser int64
	var status string
	if err := pool.QueryRow(ctx, `SELECT member_user_id, status FROM workspace_member WHERE owner_user_id = $1`, owner).Scan(&memberUser, &status); err != nil {
		t.Fatal(err)
	}
	if memberUser != member || status != "active" {
		t.Fatalf("after accept member=%d status=%s", memberUser, status)
	}

	f.h = ultraHost(owner, owner, "owner@example.com")
	id := strconv.FormatInt(memberRowID(t, pool, owner), 10)
	rec = send(d.TeamRoleHandler, http.MethodPost, "/team/"+id+"/role", url.Values{
		"_csrf": {"ok"}, "role": {"manager"}, "apt_ids": {strconv.FormatInt(apt, 10)},
	}, map[string]string{"id": id})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=updated") {
		t.Fatalf("role update status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	var role, scope string
	if err := pool.QueryRow(ctx, `SELECT role, property_scope_json FROM workspace_member WHERE owner_user_id = $1`, owner).Scan(&role, &scope); err != nil {
		t.Fatal(err)
	}
	if role != "manager" || !strings.Contains(scope, strconv.FormatInt(apt, 10)) {
		t.Fatalf("role=%s scope=%s", role, scope)
	}

	rec = send(d.TeamRoleHandler, http.MethodPost, "/team/"+id+"/role", url.Values{
		"_csrf": {"ok"}, "role": {"cleaner"}, "apt_ids": {strconv.FormatInt(otherApt, 10)},
	}, map[string]string{"id": id})
	if !strings.Contains(rec.Header().Get("Location"), "notice=invalid") {
		t.Fatalf("foreign apartment accepted: %q", rec.Header().Get("Location"))
	}

	f.h = ultraHost(other, other, "other@example.com")
	rec = send(d.TeamRoleHandler, http.MethodPost, "/team/"+id+"/role", url.Values{"_csrf": {"ok"}, "role": {"cleaner"}}, map[string]string{"id": id})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant role status %d, want 404", rec.Code)
	}
	rec = send(d.TeamRevokeHandler, http.MethodPost, "/team/"+id+"/revoke", url.Values{"_csrf": {"ok"}}, map[string]string{"id": id})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant revoke status %d, want 404", rec.Code)
	}

	f.h = ultraHost(owner, owner, "owner@example.com")
	rec = send(d.TeamRevokeHandler, http.MethodPost, "/team/"+id+"/revoke", url.Values{"_csrf": {"ok"}}, map[string]string{"id": id})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=revoked") {
		t.Fatalf("revoke status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM workspace_member WHERE owner_user_id = $1`, owner).Scan(&status); err != nil || status != "revoked" {
		t.Fatalf("status after revoke %q (%v)", status, err)
	}
	rec = send(d.TeamRevokeHandler, http.MethodPost, "/team/"+id+"/revoke", url.Values{"_csrf": {"ok"}}, map[string]string{"id": id})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second revoke status %d, want 404", rec.Code)
	}
}

func TestTeamAcceptPagePathValidation(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	f := &fakeLogin{h: ultraHost(owner, owner, "owner@example.com")}
	var seen pageData
	d := deps(pool, f, &seen)
	if rec := send(d.TeamAcceptPageHandler, http.MethodGet, "/team/accept/short", nil, map[string]string{"token": "short"}); rec.Code != http.StatusNotFound {
		t.Fatalf("short token status %d, want 404", rec.Code)
	}
	tok := "abcdefghijklmnopqrstuvwxyz012345"
	if rec := send(d.TeamAcceptPageHandler, http.MethodGet, "/team/accept/"+tok, nil, map[string]string{"token": tok}); rec.Code != http.StatusOK || !seen.Accept || seen.AcceptToken != tok {
		t.Fatalf("accept page status %d data %+v", rec.Code, seen)
	}
	if rec := send(d.TeamAcceptPostHandler, http.MethodPost, "/team/accept/"+tok, url.Values{"_csrf": {"bad"}}, map[string]string{"token": tok}); rec.Code != http.StatusForbidden {
		t.Fatalf("accept POST without CSRF status %d, want 403", rec.Code)
	}
}

func TestTeamRealLayoutRendersInviteBanner(t *testing.T) {
	pool := pgtestdb.Open(t)
	owner := mkUser(t, pool, "owner@example.com")
	f := &fakeLogin{h: ultraHost(owner, owner, "owner@example.com")}
	d := deps(pool, f, nil)
	d.Render = nil
	tok := "abcdefghijklmnopqrstuvwxyz012345"
	rec := send(d.TeamPageHandler, http.MethodGet, "/team?notice=invited&invite_token="+tok, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("real render status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`data-copy="team-invite-link"`, "https://ubyhost.example/team/accept/" + tok, "agency-team"} {
		if !strings.Contains(body, want) {
			t.Fatalf("rendered page misses %q", want)
		}
	}
}

func TestTeamI18nParity(t *testing.T) {
	raw, err := os.ReadFile("i18n.json")
	if err != nil {
		t.Fatal(err)
	}
	var cat map[string]map[string]string
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat["cs"]) == 0 || len(cat["cs"]) != len(cat["en"]) {
		t.Fatalf("cs has %d keys, en has %d", len(cat["cs"]), len(cat["en"]))
	}
	for lang, keys := range cat {
		for k, v := range keys {
			if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "—–") {
				t.Errorf("%s %s: empty or dash", lang, k)
			}
			other := "cs"
			if lang == "cs" {
				other = "en"
			}
			if _, ok := cat[other][k]; !ok {
				t.Errorf("key %s missing in %s", k, other)
			}
		}
	}
	tmpl, err := os.ReadFile("templates/team.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"team.status.invited", "team.status.active", "team.notice.invited", "team.notice.updated", "team.notice.revoked", "team.notice.invalid", "team.notice.exists"}
	for _, role := range assignableRoles {
		keys = append(keys, role.LabelKey)
	}
	for _, m := range tmplKeyRe.FindAllStringSubmatch(string(tmpl), -1) {
		keys = append(keys, m[1])
	}
	for _, k := range keys {
		for _, lang := range []string{"cs", "en"} {
			if _, ok := cat[lang][k]; !ok {
				t.Errorf("%s missing in %s", k, lang)
			}
		}
	}
}

func TestTeamDesignInvariants(t *testing.T) {
	tmpl, err := os.ReadFile("templates/team.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	css, err := os.ReadFile("../../../../static/pms-agency.css")
	if err != nil {
		t.Fatal(err)
	}
	checkDesign(t, "team.tmpl", string(tmpl))
	checkDesign(t, "pms-agency.css", string(css))
	if n := strings.Count(string(tmpl), "ui-btn-primary"); n > 1 {
		t.Fatalf("team.tmpl has %d ui-btn-primary", n)
	}
	if !strings.Contains(string(css), "gap: var(--space-4)") {
		t.Fatal("pms-agency.css lacks the 16px control gap")
	}
}

func checkDesign(t *testing.T, name, src string) {
	t.Helper()
	if strings.ContainsAny(src, "—–") {
		t.Errorf("%s: em or en dash", name)
	}
	for _, bad := range []string{"style=", "<style", "rgb(", "hsl(", "var(--acc)", "prefers-color-scheme"} {
		if strings.Contains(src, bad) {
			t.Errorf("%s: contains %q", name, bad)
		}
	}
	if m := rawColorRe.FindString(src); m != "" {
		t.Errorf("%s: raw color %q", name, m)
	}
}
