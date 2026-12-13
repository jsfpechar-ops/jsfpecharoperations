package hostweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

// TestDelegatedWorkspaceDefaultDenyAndFeatureGatePG covers Round-2 P0 Blocker #1:
// real switched session cookies are denied by default on owner-only surfaces
// (billing, stays, exports, settings), explicitly permitted only on RBAC-enforced
// routes matching their role, and immediately lose delegated access when
// UBYHOST_PMS_ENABLED is turned off.
func TestDelegatedWorkspaceDefaultDenyAndFeatureGatePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	secret := "delegated-gate-secret-0123456789abcdef"

	pmsOn := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
			return "1"
		case "UBYHOST_BILLING_ENABLED":
			return "1"
		case "UBYHOST_TERMS_VERSION":
			return "t1"
		case "UBYHOST_PRIVACY_VERSION":
			return "p1"
		case "UBYHOST_DPA_VERSION":
			return "d1"
		}
		return ""
	}
	pmsOff := func(k string) string {
		if k == "UBYHOST_PMS_ENABLED" || k == "UBYHOST_ULTRA_ENABLED" {
			return "0"
		}
		return pmsOn(k)
	}

	var ownerID, readOnlyID, managerID, apt1 int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('owner-g@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('ro-g@ex.test', 'ro-g@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&readOnlyID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('mgr-g@ex.test', 'mgr-g@ex.test', 'h', 'host', 1, 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&managerID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt 1', 1, 'a1', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	for _, uid := range []int64{ownerID, readOnlyID, managerID} {
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, '2026-01-01T00:00:00Z', 'backfill')`, uid, doc[0], doc[1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, status, plan, payment_method, founder, addon_ttlock, addon_whitelabel, apartments_billed, cancel_at_period_end, carry_czk, discount_percent, updated_at)
		VALUES ($1, 'active', 'ultra', 'card', 0, 0, 0, 1, 0, 0, 0, '2026-12-01T00:00:00Z')`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_member (
		owner_user_id, member_user_id, email, display_name, role, property_scope_json,
		invite_token_hash, status, invited_by_user_id, invited_at, accepted_at, updated_at
	) VALUES
		($1, $2, 'ro-g@ex.test', 'RO', 'read_only', '[]', '', 'active', $1, '2026-12-01T00:00:00Z', '2026-12-01T00:01:00Z', '2026-12-01T00:01:00Z'),
		($1, $3, 'mgr-g@ex.test', 'Mgr', 'manager', $4, '', 'active', $1, '2026-12-01T00:00:00Z', '2026-12-01T00:01:00Z', '2026-12-01T00:01:00Z')`,
		ownerID, readOnlyID, managerID, "["+strconv.FormatInt(apt1, 10)+"]"); err != nil {
		t.Fatal(err)
	}

	runLogin := func(tok, method, path string, env func(string) string) (*session.Host, int) {
		r := httptest.NewRequest(method, path, nil)
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		h, err := Login(rec, r, pool, env, now)
		if err != nil {
			t.Fatalf("Login(%s %s): %v", method, path, err)
		}
		return h, rec.Code
	}

	roToken := session.Sign(secret, map[string]any{"uid": readOnlyID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
	mgrToken := session.Sign(secret, map[string]any{"uid": managerID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)

	// 1. Read-only delegated member MUST get 403 on ALL owner-only & write surfaces:
	//    billing, stays, exports, settings, inbox, calendar writes, team management!
	deniedForRO := [][2]string{
		{http.MethodPost, "/predplatne/zrusit"},
		{http.MethodPost, "/predplatne"},
		{http.MethodPost, "/predplatne/zmena"},
		{http.MethodGet, "/predplatne"},
		{http.MethodPost, "/reservations"},
		{http.MethodPost, "/reservations/1/cancel"},
		{http.MethodPost, "/settings/workspace-export"},
		{http.MethodGet, "/settings"},
		{http.MethodGet, "/settings/security"},
		{http.MethodGet, "/exports"},
		{http.MethodPost, "/calendar/ari"},
		{http.MethodPost, "/calendar/assign-unit"},
		{http.MethodGet, "/calendar/pricing"},
		{http.MethodGet, "/inbox"},
		{http.MethodPost, "/inbox/1/send"},
		{http.MethodGet, "/reviews"},
		{http.MethodGet, "/team"},
		{http.MethodPost, "/team/invite"},
	}
	for _, tc := range deniedForRO {
		if h, code := runLogin(roToken, tc[0], tc[1], pmsOn); h != nil || code != http.StatusForbidden {
			t.Fatalf("read_only %s %s: got host=%v code=%d, want nil & 403", tc[0], tc[1], h != nil, code)
		}
	}

	// 2. Read-only delegated member IS allowed on read-only calendar, statements, menu, and switch!
	for _, tc := range [][2]string{
		{http.MethodGet, "/calendar"},
		{http.MethodGet, "/statements"},
		{http.MethodGet, "/statements/export.csv"},
		{http.MethodGet, "/menu"},
		{http.MethodPost, "/team/switch"},
	} {
		h, _ := runLogin(roToken, tc[0], tc[1], pmsOn)
		if h == nil || !h.Delegated || h.Workspace.ID != ownerID || h.RoleOrOwner() != team.RoleReadOnly {
			t.Fatalf("read_only %s %s denied unexpectedly: h=%+v", tc[0], tc[1], h)
		}
	}

	// 3. Property-scoped manager IS allowed on /calendar/pricing, /inbox, /reviews, /statements,
	//    and STILL denied (403) on owner-only billing/stays/exports/settings!
	for _, tc := range [][2]string{
		{http.MethodGet, "/calendar/pricing"},
		{http.MethodPost, "/calendar/ari"},
		{http.MethodGet, "/inbox"},
		{http.MethodGet, "/reviews"},
		{http.MethodGet, "/statements"},
	} {
		h, _ := runLogin(mgrToken, tc[0], tc[1], pmsOn)
		if h == nil || !h.Delegated || !h.CanAccessApartment(apt1) || h.CanAccessApartment(apt1+999) {
			t.Fatalf("manager %s %s failed: h=%+v", tc[0], tc[1], h)
		}
	}
	for _, tc := range [][2]string{
		{http.MethodPost, "/predplatne/zrusit"},
		{http.MethodPost, "/reservations"},
		{http.MethodPost, "/settings/workspace-export"},
		{http.MethodGet, "/settings"},
	} {
		if h, code := runLogin(mgrToken, tc[0], tc[1], pmsOn); h != nil || code != http.StatusForbidden {
			t.Fatalf("manager %s %s: got host=%v code=%d, want nil & 403", tc[0], tc[1], h != nil, code)
		}
	}

	// 4. Disabling UBYHOST_PMS_ENABLED=0 immediately drops delegated workspace access on existing cookie!
	hOff, _ := runLogin(mgrToken, http.MethodGet, "/calendar", pmsOff)
	if hOff == nil || hOff.Delegated || hOff.Workspace.ID != managerID || hOff.RoleOrOwner() != team.RoleOwner {
		t.Fatalf("disabling PMS must drop delegated access back to own account, got %+v", hOff)
	}
}
