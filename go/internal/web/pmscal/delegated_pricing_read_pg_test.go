package pmscal

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// TestDelegatedPricingReadModelScopesRulesPG exercises GET /calendar/pricing
// through a real delegated session (signed cookie + workspace_member row) with
// two properties in the same Ultra workspace. It verifies the scoped member
// sees only the authorized property's rules and never sees excluded-property or
// workspace-wide rule titles, channels, or date windows.
func TestDelegatedPricingReadModelScopesRulesPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	secret := "delegated-pricing-secret-0123456789abcdef"

	var ownerID, memberID, aptAllowed, aptExcluded int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('del-price-owner@ex.test', 'del-price-owner@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('del-price-member@ex.test', 'del-price-member@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&memberID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, plan, status, updated_at)
		VALUES ($1, 'ultra', 'active', $2)`, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{ownerID, memberID} {
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, $4, 'backfill')`, uid, doc[0], doc[1], nowStr); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Allowed Flat', 1, 'del-allow', $2) RETURNING id`, ownerID, nowStr).Scan(&aptAllowed); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Excluded Flat', 1, 'del-excl', $2) RETURNING id`, ownerID, nowStr).Scan(&aptExcluded); err != nil {
		t.Fatal(err)
	}
	scopeJSON := fmt.Sprintf("[%d]", aptAllowed)
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_member (owner_user_id, member_user_id, email, role, property_scope_json, status, invited_at, updated_at)
		VALUES ($1, $2, 'del-price-member@ex.test', 'manager', $3, 'active', $4, $4)`,
		ownerID, memberID, scopeJSON, nowStr); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, date_from, date_to, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Allowed Property Rule', 'seasonal', 'BDC', '2027-03-01', '2027-03-10', 1000, 10, true, $3, $3)`,
		ownerID, aptAllowed, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, date_from, date_to, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Excluded Secret Rule', 'seasonal', 'ABB', '2027-04-01', '2027-04-10', 2000, 20, true, $3, $3)`,
		ownerID, aptExcluded, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, date_from, date_to, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, NULL, 'Workspace Wide Rule', 'seasonal', 'VRB', '2027-05-01', '2027-05-10', 1500, 30, true, $2, $2)`,
		ownerID, nowStr); err != nil {
		t.Fatal(err)
	}

	deps := CalendarDeps{
		Pool: pool,
		Getenv: func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
				return "1"
			case "UBYHOST_TERMS_VERSION":
				return "t1"
			case "UBYHOST_PRIVACY_VERSION":
				return "p1"
			case "UBYHOST_DPA_VERSION":
				return "d1"
			}
			return ""
		},
		Now: func() time.Time { return now },
	}
	handler := PricingPageHandler(deps)

	// Delegated member scoped to [aptAllowed].
	memberTok := session.Sign(secret, map[string]any{"uid": memberID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
	get := func(tok, target string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", target, rec.Code)
		}
		return rec.Body.String()
	}

	catBody := get(memberTok, "/calendar/pricing?tab=categories")
	if !strings.Contains(catBody, "Allowed Flat") {
		t.Fatalf("delegated categories tab missing authorized flat")
	}
	if strings.Contains(catBody, "Excluded Flat") {
		t.Fatalf("delegated categories tab leaked excluded flat")
	}

	ruleBody := get(memberTok, "/calendar/pricing?tab=rules")
	if !strings.Contains(ruleBody, "Allowed Property Rule") {
		t.Fatalf("delegated rules tab missing authorized rule")
	}
	for _, forbidden := range []string{"Excluded Secret Rule", "2027-04-01", "2027-04-10", "Excluded Flat", "Workspace Wide Rule", "2027-05-01"} {
		if strings.Contains(ruleBody, forbidden) {
			t.Fatalf("delegated rules tab leaked out-of-scope token %q", forbidden)
		}
	}

	// Workspace owner still sees all three rules on the rules tab.
	ownerTok, err := session.IssueSession(secret, ownerID, 1, session.IssueOptions{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ownerBody := get(ownerTok, "/calendar/pricing?tab=rules")
	for _, want := range []string{"Allowed Property Rule", "Excluded Secret Rule", "Workspace Wide Rule"} {
		if !strings.Contains(ownerBody, want) {
			t.Fatalf("owner rules tab missing expected rule %q", want)
		}
	}
}
