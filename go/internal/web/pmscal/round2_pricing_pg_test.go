package pmscal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

// TestScopedManagerPricingScopeAndFullHorizonMovePG covers Round-2 P1 Blockers #3 & #4:
// (1) Scoped manager (AllowedApartmentIDs=[apt1]) can edit/delete apt1 rules,
//
//	and is DENIED (403) editing or deleting apt2 or workspace-wide (NULL) rules
//	with zero DB or pms_ari_outbox mutations.
//
// (2) Seasonal rules beyond day 30 (day +60) recalculate and push outbound.
// (3) Moving a rule from apt1 -> apt2 reverts apt1's outbound rate AND applies
//
//	the adjustment to apt2; deleting it reverts apt2's outbound rate.
func TestScopedManagerPricingScopeAndFullHorizonMovePG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var ownerID, mgrID, apt1, apt2, baseRP1, baseRP2 int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('r2-own@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('r2-mgr@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&mgrID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt 1', 1, 'r2-a1', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt 2', 1, 'r2-a2', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt2)

	for _, tc := range []struct {
		apt   int64
		extP  string
		extRT string
		extRP string
		dstRP *int64
		extNR string
	}{
		{apt1, "chx-p1", "chx-rt1", "chx-rp1", &baseRP1, "chx-nr1"},
		{apt2, "chx-p2", "chx-rt2", "chx-rp2", &baseRP2, "chx-nr2"},
	} {
		_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
			VALUES ($1, $2, 'channex', $3, $4, $5, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
			tc.apt, ownerID, tc.extP, tc.extRT, tc.extRP)
		_ = pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
			VALUES ($1, $2, 'Flex', 'CZK', $3, 200000, 1, true, 'flexible', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`,
			ownerID, tc.apt, tc.extRP).Scan(tc.dstRP)
		_, _ = pool.Exec(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, parent_rate_plan_id, plan_kind, channel_code, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, derive_offset_bps, created_at, updated_at)
			VALUES ($1, $2, $3, 'derived', 'ALL', 'Derived', 'CZK', $4, 0, 1, false, 0, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`,
			ownerID, tc.apt, *tc.dstRP, tc.extNR)
	}

	// Seed 3 rules: one on apt1, one on apt2, one workspace-wide (NULL).
	var ruleApt1, ruleApt2, ruleGlobal int64
	_ = pool.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Apt1 Rule', 'channel_markup', 'ALL', 500, 10, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, ownerID, apt1).Scan(&ruleApt1)
	_ = pool.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Apt2 Rule', 'channel_markup', 'ALL', 500, 10, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, ownerID, apt2).Scan(&ruleApt2)
	_ = pool.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, NULL, 'Global Rule', 'channel_markup', 'ALL', 500, 10, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, ownerID).Scan(&ruleGlobal)

	makeMux := func(role string, allowed []int64) *http.ServeMux {
		d := CalendarDeps{
			Pool: pool,
			Getenv: func(k string) string {
				if k == "UBYHOST_PMS_ENABLED" || k == "UBYHOST_ULTRA_ENABLED" {
					return "1"
				}
				return ""
			},
			Now: func() time.Time { return now },
			Login: func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
				return &session.Host{
					Account:             session.Account{ID: mgrID, Username: "r2-mgr@ex.test", Role: "host"},
					Workspace:           session.Account{ID: ownerID, Username: "r2-own@ex.test", Role: "host"},
					WorkspaceBilling:    &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
					Delegated:           role != team.RoleOwner,
					WorkspaceRole:       role,
					AllowedApartmentIDs: allowed,
				}, nil
			},
			CSRF: func(http.ResponseWriter, *http.Request, time.Time) bool { return true },
		}
		m := http.NewServeMux()
		m.Handle("POST /calendar/pricing/rule", PricingRulePostHandler(d))
		m.Handle("POST /calendar/pricing/rule/{id}/delete", PricingRuleDeleteHandler(d))
		return m
	}

	post := func(m *http.ServeMux, path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		return rec
	}

	// --- PART 1: Scoped Manager Authorization (Blocker #3) ---
	scopedMux := makeMux(team.RoleManager, []int64{apt1})
	var outboxBefore int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_ari_outbox`).Scan(&outboxBefore)

	// Denied: updating out-of-scope apt2 rule by submitting in-scope apartment_id=apt1!
	if rec := post(scopedMux, "/calendar/pricing/rule", url.Values{
		"rule_id": {strconv.FormatInt(ruleApt2, 10)}, "apartment_id": {strconv.FormatInt(apt1, 10)},
		"title": {"Hijacked"}, "rule_kind": {"channel_markup"}, "channel_code": {"ALL"}, "adjustment_percent": {"50"},
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped manager updating apt2 rule = %d, want 403", rec.Code)
	}
	// Denied: updating workspace-wide rule!
	if rec := post(scopedMux, "/calendar/pricing/rule", url.Values{
		"rule_id": {strconv.FormatInt(ruleGlobal, 10)}, "apartment_id": {strconv.FormatInt(apt1, 10)},
		"title": {"Hijacked Global"}, "rule_kind": {"channel_markup"}, "channel_code": {"ALL"}, "adjustment_percent": {"50"},
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped manager updating global rule = %d, want 403", rec.Code)
	}
	// Denied: deleting apt2 rule!
	if rec := post(scopedMux, "/calendar/pricing/rule/"+strconv.FormatInt(ruleApt2, 10)+"/delete", url.Values{}); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped manager deleting apt2 rule = %d, want 403", rec.Code)
	}
	// Denied: deleting workspace-wide (NULL) rule!
	if rec := post(scopedMux, "/calendar/pricing/rule/"+strconv.FormatInt(ruleGlobal, 10)+"/delete", url.Values{}); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped manager deleting global rule = %d, want 403", rec.Code)
	}
	// Verify rules & outbox are completely untouched!
	var outboxAfterDenials int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pms_ari_outbox`).Scan(&outboxAfterDenials)
	if outboxAfterDenials != outboxBefore {
		t.Fatalf("denied requests wrote %d outbox rows, want 0", outboxAfterDenials-outboxBefore)
	}
	var globalStillExists bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pms_pricing_rule WHERE id = $1 AND title = 'Global Rule')`, ruleGlobal).Scan(&globalStillExists)
	if !globalStillExists {
		t.Fatal("denied request mutated or deleted Global Rule")
	}

	// Allowed: scoped manager CAN update their in-scope apt1 rule!
	if rec := post(scopedMux, "/calendar/pricing/rule", url.Values{
		"rule_id": {strconv.FormatInt(ruleApt1, 10)}, "apartment_id": {strconv.FormatInt(apt1, 10)},
		"title": {"Apt1 Updated"}, "rule_kind": {"channel_markup"}, "channel_code": {"ALL"}, "adjustment_percent": {"10"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("scoped manager updating in-scope apt1 rule = %d, want 303", rec.Code)
	}

	// --- PART 2: 365-Day Seasonal Window & Cross-Property Rule Move (Blocker #4) ---
	// Clean out earlier rules so base math is crystal clear (200000 base minor).
	_, _ = pool.Exec(ctx, `DELETE FROM pms_pricing_rule WHERE owner_user_id = $1`, ownerID)
	_, _ = pool.Exec(ctx, `DELETE FROM pms_ari_outbox WHERE owner_user_id = $1`, ownerID)

	ownerMux := makeMux(team.RoleOwner, nil)
	farDay := "2027-02-10" // Day +63, well beyond old 30-day cap!

	latestRateForDay := func(aptID int64, extRP, targetDay string) int64 {
		t.Helper()
		var payload string
		if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'restrictions' ORDER BY id DESC LIMIT 1`,
			ownerID, aptID).Scan(&payload); err != nil {
			t.Fatalf("outbox for apt %d: %v", aptID, err)
		}
		var updates []pms.RestrictionUpdate
		if err := json.Unmarshal([]byte(payload), &updates); err != nil {
			t.Fatal(err)
		}
		for _, u := range updates {
			if u.RatePlanID == extRP && u.DateFrom <= targetDay && u.DateTo >= targetDay && u.Rate != nil {
				return *u.Rate
			}
		}
		t.Fatalf("no rate found for apt=%d rp=%s day=%s in payload=%s", aptID, extRP, targetDay, payload)
		return 0
	}

	// 1. Create seasonal +25% rule on apt1 for 2027-02-07..2027-02-14 -> day +63 MUST push 250000!
	if rec := post(ownerMux, "/calendar/pricing/rule", url.Values{
		"apartment_id": {strconv.FormatInt(apt1, 10)}, "title": {"Winter Peak"},
		"rule_kind": {"seasonal"}, "channel_code": {"ALL"},
		"date_from": {"2027-02-07"}, "date_to": {"2027-02-14"}, "adjustment_percent": {"25"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create far seasonal rule = %d, want 303", rec.Code)
	}
	if got := latestRateForDay(apt1, "chx-nr1", farDay); got != 250000 {
		t.Fatalf("apt1 far seasonal day %s rate = %d, want 250000", farDay, got)
	}

	// 2. Move rule from apt1 -> apt2! apt1 MUST revert to 200000 AND apt2 MUST rise to 250000!
	var seasonalID int64
	_ = pool.QueryRow(ctx, `SELECT id FROM pms_pricing_rule WHERE owner_user_id = $1 AND title = 'Winter Peak'`, ownerID).Scan(&seasonalID)
	if rec := post(ownerMux, "/calendar/pricing/rule", url.Values{
		"rule_id": {strconv.FormatInt(seasonalID, 10)}, "apartment_id": {strconv.FormatInt(apt2, 10)},
		"title": {"Winter Peak"}, "rule_kind": {"seasonal"}, "channel_code": {"ALL"},
		"date_from": {"2027-02-07"}, "date_to": {"2027-02-14"}, "adjustment_percent": {"25"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("move seasonal rule apt1->apt2 = %d, want 303", rec.Code)
	}
	if got1 := latestRateForDay(apt1, "chx-nr1", farDay); got1 != 200000 {
		t.Fatalf("apt1 did NOT revert after rule moved to apt2: got %d, want 200000", got1)
	}
	if got2 := latestRateForDay(apt2, "chx-nr2", farDay); got2 != 250000 {
		t.Fatalf("apt2 did NOT receive adjustment after rule move: got %d, want 250000", got2)
	}

	// 3. Delete rule -> apt2 MUST revert to 200000!
	if rec := post(ownerMux, "/calendar/pricing/rule/"+strconv.FormatInt(seasonalID, 10)+"/delete", url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete seasonal rule = %d, want 303", rec.Code)
	}
	if got2After := latestRateForDay(apt2, "chx-nr2", farDay); got2After != 200000 {
		t.Fatalf("apt2 did NOT revert after rule delete: got %d, want 200000", got2After)
	}
}
