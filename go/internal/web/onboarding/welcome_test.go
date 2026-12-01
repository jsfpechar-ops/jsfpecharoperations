package onboarding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %s: %v", sql, err)
	}
}

func addHostCookie(t *testing.T, req *http.Request, getenv func(string) string, uid, sv int64, at time.Time) {
	t.Helper()
	req.AddCookie(&http.Cookie{
		Name:  session.CookieName,
		Value: session.Sign(getenv("UBYHOST_SECRET_KEY"), map[string]any{"uid": uid, "sv": sv, "iat": at.Unix()}, at),
	})
}

func addCSRFCookie(req *http.Request, nonce string) {
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: nonce})
}

func signedCSRFToken(t *testing.T, getenv func(string) string, cookie string, at time.Time) string {
	t.Helper()
	sum := sha256.Sum256([]byte(cookie))
	tok, err := secure.NewTimedSerializer(getenv("UBYHOST_SECRET_KEY"), "ubyhost-csrf").Dumps(map[string]any{"nonce": hex.EncodeToString(sum[:])}, at)
	if err != nil {
		t.Fatalf("sign csrf: %v", err)
	}
	return tok
}

func seedLegalAcceptance(t *testing.T, pool *pgxpool.Pool, userIDs ...int64) {
	t.Helper()
	for _, uid := range userIDs {
		for doc, ver := range map[string]string{"terms": "1.7", "privacy": "1.8", "dpa": "1.8"} {
			mustExec(t, pool, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method) VALUES ($1, $2, $3, '2026-01-01T00:00:00+00:00', 'clickwrap')`, uid, doc, ver)
		}
	}
}

func TestWelcomeRedirectAndTrialBanner(t *testing.T) {
	pool := testPool(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	env := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return "test-welcome-secret-key-32-bytes!!"
		case "UBYHOST_PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		}
		return ""
	}
	mustExec(t, pool, `INSERT INTO user_account (id, username, password_hash, email, role, active, session_version, created_at) VALUES
		(7401, 'welcomehost', 'x', 'novak@example.com', 'host', 1, 1, '2026-01-01T00:00:00+00:00')`)
	seedLegalAcceptance(t, pool, 7401)
	mustExec(t, pool, `INSERT INTO billing_account (owner_user_id, status, trial_ends_at, updated_at) VALUES
		(7401, 'trialing', '2026-12-15', '2026-12-01T00:00:00+00:00')`)

	mux := http.NewServeMux()
	RegisterWelcome(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, pool, env, func() time.Time { return now })

	// 0 apartments -> renders /welcome with trial end date dd.mm.yyyy.
	req := httptest.NewRequest(http.MethodGet, "/welcome", nil)
	addHostCookie(t, req, env, 7401, 1, now)
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "cs"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /welcome: status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Vítejte v UbyHostu! Za 2 minuty máte vše připravené.",
		"15.12.2026",
		"Policii se nic neposílá, dokud sami nezapnete UbyPort.",
		`href="/welcome/property"`,
		"<dialog",
		"<details",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /welcome missing %q", want)
		}
	}
	if strings.Contains(body, "—") {
		t.Error("GET /welcome contains forbidden em dash")
	}

	// With >= 1 apartment -> redirects 303 to /.
	mustExec(t, pool, `INSERT INTO apartment (id, owner_user_id, internal_name, created_at) VALUES (7410, 7401, 'Flat 1', '2026-12-01T00:00:00+00:00')`)
	req2 := httptest.NewRequest(http.MethodGet, "/welcome", nil)
	addHostCookie(t, req2, env, 7401, 1, now)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusSeeOther || rec2.Header().Get("Location") != "/" {
		t.Fatalf("GET /welcome with apartment: status %d loc %q", rec2.Code, rec2.Header().Get("Location"))
	}

	// With ?tour=1 -> stays on /welcome even when apartment exists.
	req3 := httptest.NewRequest(http.MethodGet, "/welcome?tour=1", nil)
	addHostCookie(t, req3, env, 7401, 1, now)
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /welcome?tour=1: status %d", rec3.Code)
	}
}

func TestWelcomePropertyARESAndAtomicCreate(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	env := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return "test-welcome-secret-key-32-bytes!!"
		case "UBYHOST_PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		}
		return ""
	}
	mustExec(t, pool, `INSERT INTO user_account (id, username, password_hash, email, role, active, session_version, created_at) VALUES
		(7501, 'step1host', 'x', 'host@vinohrady.cz', 'host', 1, 1, '2026-01-01T00:00:00+00:00')`)
	seedLegalAcceptance(t, pool, 7501)

	// Mock ARES server.
	aresSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"obchodniJmeno":"Ubytování Novák s.r.o.","sidlo":{"textovaAdresa":"Korunní 12, 120 00 Praha 2"}}`))
	}))
	defer aresSrv.Close()
	origURL := welcomeARESURL
	welcomeARESURL = aresSrv.URL + "/%s"
	defer func() {
		welcomeARESURL = origURL
		welcomeARESMu.Lock()
		welcomeARESCache = map[string]welcomeARESCacheEntry{}
		welcomeARESMu.Unlock()
	}()

	mux := http.NewServeMux()
	RegisterWelcome(mux, func(_ string, h http.HandlerFunc) http.Handler { return h }, pool, env, func() time.Time { return now })

	// GET /welcome/property prefills verified host email and 15:00 / 10:00 defaults.
	getReq := httptest.NewRequest(http.MethodGet, "/welcome/property", nil)
	addHostCookie(t, getReq, env, 7501, 1, now)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /welcome/property: status %d", getRec.Code)
	}
	if !strings.Contains(getRec.Body.String(), `value="host@vinohrady.cz"`) {
		t.Error("expected host email to be prefilled")
	}

	csrfToken := signedCSRFToken(t, env, "nonce123", now)

	// POST /welcome/ares returns JSON with name & seat.
	aresForm := url.Values{"_csrf": {csrfToken}, "ico": {"27074358"}}
	aresReq := httptest.NewRequest(http.MethodPost, "/welcome/ares", strings.NewReader(aresForm.Encode()))
	aresReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addHostCookie(t, aresReq, env, 7501, 1, now)
	addCSRFCookie(aresReq, "nonce123")
	aresRec := httptest.NewRecorder()
	mux.ServeHTTP(aresRec, aresReq)
	if aresRec.Code != http.StatusOK {
		t.Fatalf("POST /welcome/ares: status %d body %s", aresRec.Code, aresRec.Body.String())
	}
	var aresResp map[string]any
	if err := json.Unmarshal(aresRec.Body.Bytes(), &aresResp); err != nil {
		t.Fatalf("ares json: %v", err)
	}
	if aresResp["ok"] != true || aresResp["name"] != "Ubytování Novák s.r.o." {
		t.Fatalf("unexpected ares response: %+v", aresResp)
	}

	// POST /welcome/property without operator fails with 400 and creates NOTHING.
	badForm := url.Values{
		"_csrf":         {csrfToken},
		"internal_name": {"Apartmán Vinohrady"},
		"addr_obec":     {"Praha"},
		"addr_house_no": {"12"},
		"addr_zip":      {"12000"},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/welcome/property", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addHostCookie(t, badReq, env, 7501, 1, now)
	addCSRFCookie(badReq, "nonce123")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("POST without operator: status %d, want 400", badRec.Code)
	}
	var aptCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM apartment WHERE owner_user_id = 7501`).Scan(&aptCount)
	if aptCount != 0 {
		t.Fatalf("apartment created despite missing operator: count=%d", aptCount)
	}

	// POST /welcome/property with valid operator + property atomically creates both and redirects to guest_link.
	okForm := url.Values{
		"_csrf":                  {csrfToken},
		"operator_ico":           {"27074358"},
		"operator_name":          {"Ubytování Novák s.r.o."},
		"operator_seat":          {"Korunní 12, 120 00 Praha 2"},
		"operator_contact_email": {"host@vinohrady.cz"},
		"internal_name":          {"Apartmán Vinohrady"},
		"addr_street":            {"Korunní"},
		"addr_house_no":          {"12"},
		"addr_obec":              {"Praha"},
		"addr_zip":               {"12000"},
		"checkin_hour":           {"15"},
		"checkout_hour":          {"10"},
	}
	okReq := httptest.NewRequest(http.MethodPost, "/welcome/property", strings.NewReader(okForm.Encode()))
	okReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addHostCookie(t, okReq, env, 7501, 1, now)
	addCSRFCookie(okReq, "nonce123")
	okRec := httptest.NewRecorder()
	mux.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusSeeOther {
		t.Fatalf("POST valid property: status %d body %s", okRec.Code, okRec.Body.String())
	}
	loc := okRec.Header().Get("Location")
	if !strings.HasSuffix(loc, "/setup/guest_link") {
		t.Fatalf("redirect location %q, want .../setup/guest_link", loc)
	}

	var entID, aptID int64
	var mode string
	var hours, cin, cout int64
	var tok, pin string
	err := pool.QueryRow(ctx, `SELECT id, legal_entity_id, automation_mode, submit_after_hours, checkin_hour, checkout_hour, permalink_token, permalink_pin
		FROM apartment WHERE owner_user_id = 7501`).Scan(&aptID, &entID, &mode, &hours, &cin, &cout, &tok, &pin)
	if err != nil {
		t.Fatalf("created apartment query: %v", err)
	}
	if entID == 0 || mode != "scheduled" || hours != 24 || cin != 15 || cout != 10 || tok == "" || len(pin) != 6 {
		t.Fatalf("unexpected apartment values: ent=%d mode=%s hours=%d cin=%d cout=%d tok=%q pin=%q", entID, mode, hours, cin, cout, tok, pin)
	}
	st, err := Load(ctx, PoolSettings(pool), aptID)
	if err != nil || st == nil || st.Steps["property"] != "done" {
		t.Fatalf("expected property step done, got %+v err=%v", st, err)
	}
}
