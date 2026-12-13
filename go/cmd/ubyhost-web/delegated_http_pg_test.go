package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// TestDelegatedSessionsFullMuxHTTPPG proves Round-2 P0 Blocker #1 end-to-end
// through the real production HTTP mux with real CSRF tokens and real switched
// session cookies obtained from POST /team/switch:
//   - Read-only delegated member is denied (403) on real billing, stays,
//     exports, and settings routes with zero DB mutations, while allowed on
//     /calendar and /statements.
//   - Property-scoped manager can access only permitted properties.
//   - Disabling UBYHOST_PMS_ENABLED=0 immediately blocks POST /team/switch (404)
//     and drops delegated access on already-issued switched cookies.
func TestDelegatedSessionsFullMuxHTTPPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const secret = "full-mux-delegated-test-secret-0123456789"
	t.Setenv("UBYHOST_SECRET_KEY", secret)
	t.Setenv("UBYHOST_PMS_ENABLED", "1")
	t.Setenv("UBYHOST_ULTRA_ENABLED", "1")
	t.Setenv("UBYHOST_BILLING_ENABLED", "1")
	t.Setenv("UBYHOST_TERMS_VERSION", "t1")
	t.Setenv("UBYHOST_PRIVACY_VERSION", "p1")
	t.Setenv("UBYHOST_DPA_VERSION", "d1")

	var ownerID, roID, mgrID, apt1, apt2 int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('own-mux@ex.test', 'own-mux@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('ro-mux@ex.test', 'ro-mux@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&roID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('mgr-mux@ex.test', 'mgr-mux@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&mgrID)

	for _, uid := range []int64{ownerID, roID, mgrID} {
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			_, _ = pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, '2026-01-01T00:00:00Z', 'backfill')`, uid, doc[0], doc[1])
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, payment_method, founder, addon_ttlock, addon_whitelabel, apartments_billed, cancel_at_period_end, carry_czk, discount_percent, updated_at)
		VALUES ($1, 'active', 'ultra', 'card', 0, 0, 0, 2, 0, 0, 0, '2026-12-01T00:00:00Z')`, ownerID); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Permitted Apt', 1, 'perm-tok', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Forbidden Apt', 1, 'forb-tok', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt2)
	var mgrOwnApt int64
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Manager Own Apt', 1, 'mgrown-tok', '2026-01-01T00:00:00Z') RETURNING id`, mgrID).Scan(&mgrOwnApt)

	today := now.Format(time.DateOnly)
	checkout := now.AddDate(0, 0, 3).Format(time.DateOnly)
	var res1, res2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, declared_guests, created_at, updated_at)
		VALUES ($1, 'direct', 'uid-allowed', $2, $3, 'Allowed Guest Alice', 'active', 1, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
		apt1, today, checkout).Scan(&res1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, declared_guests, created_at, updated_at)
		VALUES ($1, 'booking', 'uid-secret', $2, $3, 'Secret Guest Bob', 'active', 1, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
		apt2, today, checkout).Scan(&res2); err != nil {
		t.Fatal(err)
	}
	// Seed an open alert and an unread inbox thread on Forbidden Apt to prove
	// the shared shell never leaks forbidden property names or badges either.
	if _, err := pool.Exec(ctx, `INSERT INTO alert (owner_user_id, level, kind, apartment_id, reservation_id, dedupe_key, message, detail, created_at)
		VALUES ($1, 'warning', 'guest_missing', $2, $3, 'forb-alert', 'Secret Alert Forbidden Apt', 'Secret detail Bob', '2026-12-01T00:00:00Z')`,
		ownerID, apt2, res2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, reservation_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'channex', 'thr-secret', 'BDC', 'Secret Guest Bob', false, false, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
		ownerID, apt2, res2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_member (
		owner_user_id, member_user_id, email, display_name, role, property_scope_json,
		invite_token_hash, status, invited_by_user_id, invited_at, accepted_at, updated_at
	) VALUES
		($1, $2, 'ro-mux@ex.test', 'RO', 'read_only', '[]', '', 'active', $1, '2026-12-01T00:00:00Z', '2026-12-01T00:01:00Z', '2026-12-01T00:01:00Z'),
		($1, $3, 'mgr-mux@ex.test', 'Mgr', 'manager', $4, '', 'active', $1, '2026-12-01T00:00:00Z', '2026-12-01T00:01:00Z', '2026-12-01T00:01:00Z')`,
		ownerID, roID, mgrID, "["+strconv.FormatInt(apt1, 10)+"]"); err != nil {
		t.Fatal(err)
	}

	mux := newMux(&metrics{counts: map[key]int64{}}, pool)

	const csrfNonce = "csrf-nonce-123456"
	nonceSum := sha256.Sum256([]byte(csrfNonce))
	csrfToken, err := secure.NewTimedSerializer(secret, "ubyhost-csrf").Dumps(map[string]any{"nonce": hex.EncodeToString(nonceSum[:])}, now)
	if err != nil {
		t.Fatal(err)
	}
	csrfCk := &http.Cookie{Name: "ubyhost_csrf", Value: csrfNonce}

	reqAs := func(ck *http.Cookie, method, path string, form url.Values) *httptest.ResponseRecorder {
		if method == http.MethodPost {
			if form == nil {
				form = url.Values{}
			}
			form.Set("_csrf", csrfToken)
		}
		var body *strings.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		} else {
			body = strings.NewReader("")
		}
		r := httptest.NewRequest(method, path, body)
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if method == http.MethodPost {
			r.Header.Set("Origin", "http://example.com")
		}
		r.AddCookie(ck)
		r.AddCookie(csrfCk)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	switchViaHTTP := func(uid int64) (*http.Cookie, string) {
		t.Helper()
		baseCk := &http.Cookie{Name: session.CookieName, Value: session.Sign(secret, map[string]any{"uid": uid, "sv": int64(1), "iat": now.Unix()}, now)}
		rec := reqAs(baseCk, http.MethodPost, "/team/switch", url.Values{"workspace_id": {strconv.FormatInt(ownerID, 10)}})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST /team/switch uid=%d = %d body=%q, want 303", uid, rec.Code, rec.Body.String())
		}
		loc := rec.Header().Get("Location")
		for _, c := range rec.Result().Cookies() {
			if c.Name == session.CookieName {
				return c, loc
			}
		}
		t.Fatalf("POST /team/switch did not set %s cookie", session.CookieName)
		return nil, ""
	}

	roCookie, roLoc := switchViaHTTP(roID)
	mgrCookie, mgrLoc := switchViaHTTP(mgrID)

	// Round-3 P0: workspace switch redirects delegated users to /calendar, NOT /!
	if roLoc != "/calendar" {
		t.Fatalf("read_only POST /team/switch Location = %q, want /calendar", roLoc)
	}
	if mgrLoc != "/calendar" {
		t.Fatalf("manager POST /team/switch Location = %q, want /calendar", mgrLoc)
	}

	// Follow the real switch redirect for the scoped manager: only Permitted Apt
	// and Allowed Guest Alice appear; Forbidden Apt, Secret Guest Bob, and the
	// forbidden alert / inbox badge must NOT appear anywhere in the HTML.
	landed := reqAs(mgrCookie, http.MethodGet, mgrLoc, nil)
	if landed.Code != http.StatusOK {
		t.Fatalf("scoped manager GET %s = %d, want 200", mgrLoc, landed.Code)
	}
	landedBody := landed.Body.String()
	if !strings.Contains(landedBody, "Permitted Apt") || !strings.Contains(landedBody, "Allowed Guest Alice") {
		t.Fatalf("scoped manager landing page missing permitted property/stay")
	}
	for _, secretStr := range []string{"Forbidden Apt", "Secret Guest Bob", "Secret Alert Forbidden Apt", "data-inbox-badge"} {
		if strings.Contains(landedBody, secretStr) {
			t.Fatalf("scoped manager landing page leaked %q", secretStr)
		}
	}

	// Direct visits to the owner-wide dashboard GET / (and /?cal_view=auto)
	// with the delegated session must be denied (403) and leak no owner data.
	for _, dashPath := range []string{"/", "/?cal_view=auto"} {
		rec := reqAs(mgrCookie, http.MethodGet, dashPath, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("delegated manager GET %s = %d, want 403", dashPath, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Forbidden Apt") || strings.Contains(rec.Body.String(), "Secret Guest Bob") {
			t.Fatalf("delegated manager GET %s leaked owner data", dashPath)
		}
	}
	if rec := reqAs(roCookie, http.MethodGet, "/", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("delegated read_only GET / = %d, want 403", rec.Code)
	}

	// Workspace owner visiting GET / directly still receives 200 OK with both properties.
	ownerCk := &http.Cookie{Name: session.CookieName, Value: session.Sign(secret, map[string]any{"uid": ownerID, "sv": int64(1), "iat": now.Unix()}, now)}
	ownerDash := reqAs(ownerCk, http.MethodGet, "/", nil)
	if ownerDash.Code != http.StatusOK {
		t.Fatalf("owner GET / = %d, want 200", ownerDash.Code)
	}
	if !strings.Contains(ownerDash.Body.String(), "Permitted Apt") || !strings.Contains(ownerDash.Body.String(), "Forbidden Apt") {
		t.Fatalf("owner GET / missing own workspace properties")
	}

	// Returning to the manager's own workspace (workspace_id=0) redirects to /
	// and following that redirect shows the manager's own dashboard (200 OK).
	retRec := reqAs(mgrCookie, http.MethodPost, "/team/switch", url.Values{"workspace_id": {"0"}})
	if retRec.Code != http.StatusSeeOther || retRec.Header().Get("Location") != "/" {
		t.Fatalf("return POST /team/switch = %d loc=%q, want 303 /", retRec.Code, retRec.Header().Get("Location"))
	}
	var returnedCk *http.Cookie
	for _, c := range retRec.Result().Cookies() {
		if c.Name == session.CookieName {
			returnedCk = c
		}
	}
	if returnedCk == nil {
		t.Fatalf("return POST /team/switch did not issue session cookie")
	}
	ownDash := reqAs(returnedCk, http.MethodGet, "/", nil)
	if ownDash.Code != http.StatusOK {
		t.Fatalf("returned manager GET / = %d, want 200", ownDash.Code)
	}
	ownDashBody := ownDash.Body.String()
	if !strings.Contains(ownDashBody, "Manager Own Apt") {
		t.Fatalf("returned manager GET / missing own property")
	}
	if strings.Contains(ownDashBody, "Forbidden Apt") || strings.Contains(ownDashBody, "Permitted Apt") {
		t.Fatalf("returned manager GET / leaked owner workspace properties")
	}

	// 1. Read-only delegated member DENIED (403) on billing, stays, exports, settings!
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodPost, "/predplatne/zrusit"},
		{http.MethodPost, "/predplatne"},
		{http.MethodPost, "/reservations"},
		{http.MethodPost, "/settings/workspace-export"},
		{http.MethodGet, "/settings"},
	} {
		if rec := reqAs(roCookie, tc.method, tc.path, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("read_only %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	// Verify owner's billing account was NOT cancelled!
	var billingStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM billing_account WHERE owner_user_id = $1`, ownerID).Scan(&billingStatus); err != nil || billingStatus != "active" {
		t.Fatalf("owner billing status mutated to %q (err=%v), want active", billingStatus, err)
	}

	// Read-only delegated member ALLOWED (200) on /calendar and /statements!
	if rec := reqAs(roCookie, http.MethodGet, "/calendar", nil); rec.Code != http.StatusOK {
		t.Fatalf("read_only GET /calendar = %d, want 200", rec.Code)
	}
	if rec := reqAs(roCookie, http.MethodGet, "/statements?month=2026-12", nil); rec.Code != http.StatusOK {
		t.Fatalf("read_only GET /statements = %d, want 200", rec.Code)
	}

	// 2. Property-scoped manager ALLOWED on apt1 statements, DENIED (404) on apt2 statements!
	if rec := reqAs(mgrCookie, http.MethodGet, "/statements?month=2026-12&apartment_id="+strconv.FormatInt(apt1, 10), nil); rec.Code != http.StatusOK {
		t.Fatalf("manager GET /statements apt1 = %d, want 200", rec.Code)
	}
	if rec := reqAs(mgrCookie, http.MethodGet, "/statements?month=2026-12&apartment_id="+strconv.FormatInt(apt2, 10), nil); rec.Code != http.StatusNotFound {
		t.Fatalf("manager GET /statements out-of-scope apt2 = %d, want 404", rec.Code)
	}

	// 3. Disabling UBYHOST_PMS_ENABLED=0 immediately blocks POST /team/switch (404)
	//    AND drops delegated access on already-issued cookies!
	t.Setenv("UBYHOST_PMS_ENABLED", "0")
	if rec := reqAs(roCookie, http.MethodPost, "/team/switch", url.Values{"workspace_id": {strconv.FormatInt(ownerID, 10)}}); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /team/switch with PMS off = %d, want 404", rec.Code)
	}
	if rec := reqAs(roCookie, http.MethodGet, "/statements?month=2026-12", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delegated cookie with PMS off GET /statements = %d, want 404", rec.Code)
	}
}
