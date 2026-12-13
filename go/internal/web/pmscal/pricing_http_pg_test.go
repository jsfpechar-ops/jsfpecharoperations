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

type stubRatePlanProvider struct {
	pms.Provider
	createdID string
	calls     int
}

func (s *stubRatePlanProvider) CreateRatePlan(_ context.Context, rp pms.RatePlan) (pms.RatePlan, error) {
	s.calls++
	rp.ID = s.createdID
	return rp, nil
}

// TestAllFivePricingPOSTRoutesAndProviderPayloadsPG covers Finding #6 and the
// M2 pricing HTTP coverage gap: exercises all 5 pricing POST routes over HTTP
// against real PostgreSQL 17 (missing CSRF -> 403, foreign IDs -> 404,
// provider rate-plan provisioning, and outbound pms_ari_outbox payloads after
// plan create, channel rule create, edit, and delete).
func TestAllFivePricingPOSTRoutesAndProviderPayloadsPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var ownerID, foreignID, apt1, foreignApt, baseRP, foreignRP int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('p-own@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('p-for@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&foreignID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Owned Flat', 1, 'own-f', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Foreign Flat', 1, 'for-f', '2026-01-01T00:00:00Z') RETURNING id`, foreignID).Scan(&foreignApt)

	_, _ = pool.Exec(ctx, `INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'chx-p1', 'chx-rt1', 'chx-rp-base', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`, apt1, ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
		VALUES ($1, $2, 'Flexible', 'CZK', 'chx-rp-base', 200000, 1, true, 'flexible', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, ownerID, apt1).Scan(&baseRP)
	_ = pool.QueryRow(ctx, `INSERT INTO property_rate_plan (owner_user_id, apartment_id, title, currency, external_rate_plan_id, base_price_minor, default_min_stay, is_default, plan_kind, created_at, updated_at)
		VALUES ($1, $2, 'Foreign Flex', 'CZK', 'chx-rp-for', 200000, 1, true, 'flexible', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, foreignID, foreignApt).Scan(&foreignRP)

	var foreignCat, foreignRule int64
	_ = pool.QueryRow(ctx, `INSERT INTO pms_space_category (owner_user_id, provider, title, created_at, updated_at)
		VALUES ($1, 'channex', 'Foreign Cat', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, foreignID).Scan(&foreignCat)
	_ = pool.QueryRow(ctx, `INSERT INTO pms_pricing_rule (owner_user_id, apartment_id, title, rule_kind, channel_code, adjustment_bps, priority, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Foreign Rule', 'channel_markup', 'BDC', 1000, 10, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, foreignID, foreignApt).Scan(&foreignRule)

	prov := &stubRatePlanProvider{createdID: "chx-rp-bdc-auto"}
	deps := CalendarDeps{
		Pool: pool,
		Getenv: func(k string) string {
			if k == "UBYHOST_PMS_ENABLED" || k == "UBYHOST_ULTRA_ENABLED" {
				return "1"
			}
			return ""
		},
		Now:      func() time.Time { return now },
		Provider: prov,
		Login: func(_ http.ResponseWriter, _ *http.Request, _ time.Time) (*session.Host, error) {
			return &session.Host{
				Account:          session.Account{ID: ownerID, Username: "p-own@ex.test", Role: "host"},
				Workspace:        session.Account{ID: ownerID, Username: "p-own@ex.test", Role: "host"},
				WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
				WorkspaceRole:    team.RoleOwner,
			}, nil
		},
		CSRF: func(w http.ResponseWriter, r *http.Request, _ time.Time) bool {
			if r.PostFormValue("_csrf") != "ok" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return false
			}
			return true
		},
	}

	mux := http.NewServeMux()
	mux.Handle("POST /calendar/pricing/category", PricingCategoryPostHandler(deps))
	mux.Handle("POST /calendar/pricing/unit-category", PricingUnitCategoryPostHandler(deps))
	mux.Handle("POST /calendar/pricing/rate-plan", PricingRatePlanPostHandler(deps))
	mux.Handle("POST /calendar/pricing/rule", PricingRulePostHandler(deps))
	mux.Handle("POST /calendar/pricing/rule/{id}/delete", PricingRuleDeleteHandler(deps))

	post := func(path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Missing CSRF MUST return 403 on ALL 5 routes!
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/calendar/pricing/category", url.Values{"title": {"Cat"}}},
		{"/calendar/pricing/unit-category", url.Values{"apartment_id": {strconv.FormatInt(apt1, 10)}}},
		{"/calendar/pricing/rate-plan", url.Values{"parent_rate_plan_id": {strconv.FormatInt(baseRP, 10)}, "plan_kind": {"non_refundable"}, "title": {"NR"}, "offset_percent": {"-10"}}},
		{"/calendar/pricing/rule", url.Values{"title": {"R"}, "rule_kind": {"channel_markup"}, "channel_code": {"BDC"}, "adjustment_percent": {"15"}}},
		{"/calendar/pricing/rule/" + strconv.FormatInt(foreignRule, 10) + "/delete", url.Values{}},
	} {
		if rec := post(tc.path, tc.form); rec.Code != http.StatusForbidden {
			t.Fatalf("%s missing CSRF = %d, want 403", tc.path, rec.Code)
		}
	}

	// 2. Foreign IDs MUST return 404!
	if rec := post("/calendar/pricing/unit-category", url.Values{"_csrf": {"ok"}, "apartment_id": {strconv.FormatInt(foreignApt, 10)}}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign apartment unit-category = %d, want 404", rec.Code)
	}
	if rec := post("/calendar/pricing/unit-category", url.Values{"_csrf": {"ok"}, "apartment_id": {strconv.FormatInt(apt1, 10)}, "category_id": {strconv.FormatInt(foreignCat, 10)}}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign category unit-category = %d, want 404", rec.Code)
	}
	if rec := post("/calendar/pricing/rate-plan", url.Values{"_csrf": {"ok"}, "parent_rate_plan_id": {strconv.FormatInt(foreignRP, 10)}, "plan_kind": {"non_refundable"}, "title": {"NR"}, "offset_percent": {"-10"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign parent rate-plan = %d, want 404", rec.Code)
	}
	if rec := post("/calendar/pricing/rule", url.Values{"_csrf": {"ok"}, "apartment_id": {strconv.FormatInt(foreignApt, 10)}, "title": {"R"}, "rule_kind": {"channel_markup"}, "channel_code": {"BDC"}, "adjustment_percent": {"15"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign apartment rule = %d, want 404", rec.Code)
	}
	if rec := post("/calendar/pricing/rule/"+strconv.FormatInt(foreignRule, 10)+"/delete", url.Values{"_csrf": {"ok"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign rule delete = %d, want 404", rec.Code)
	}

	// 3. Successful Route 1 & 2: create category + assign unit.
	if rec := post("/calendar/pricing/category", url.Values{"_csrf": {"ok"}, "title": {"Deluxe"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create category = %d, want 303", rec.Code)
	}
	var catID int64
	_ = pool.QueryRow(ctx, `SELECT id FROM pms_space_category WHERE owner_user_id = $1 AND title = 'Deluxe'`, ownerID).Scan(&catID)
	if rec := post("/calendar/pricing/unit-category", url.Values{"_csrf": {"ok"}, "apartment_id": {strconv.FormatInt(apt1, 10)}, "category_id": {strconv.FormatInt(catID, 10)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("assign unit-category = %d, want 303", rec.Code)
	}

	latestOutboundRate := func() int64 {
		t.Helper()
		var payload string
		if err := pool.QueryRow(ctx, `SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND kind = 'restrictions' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var updates []pms.RestrictionUpdate
		if err := json.Unmarshal([]byte(payload), &updates); err != nil {
			t.Fatal(err)
		}
		for _, u := range updates {
			if u.RatePlanID == "chx-rp-bdc-auto" && u.Rate != nil {
				return *u.Rate
			}
		}
		t.Fatalf("missing chx-rp-bdc-auto in payload %s", payload)
		return 0
	}

	// 4. Route 3: Create BDC Non-Refundable (-10%) plan -> provisions provider UUID & pushes 180000!
	if rec := post("/calendar/pricing/rate-plan", url.Values{
		"_csrf": {"ok"}, "parent_rate_plan_id": {strconv.FormatInt(baseRP, 10)},
		"plan_kind": {"non_refundable"}, "channel_code": {"BDC"}, "title": {"BDC NR"}, "offset_percent": {"-10"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create rate-plan = %d, want 303", rec.Code)
	}
	if prov.calls != 1 {
		t.Fatalf("provider CreateRatePlan calls = %d, want 1", prov.calls)
	}
	if got := latestOutboundRate(); got != 180000 {
		t.Fatalf("outbound rate after plan create = %d, want 180000", got)
	}

	// 5. Route 4: Create BDC +15% markup rule -> outbound payload immediately updates to 207000!
	if rec := post("/calendar/pricing/rule", url.Values{
		"_csrf": {"ok"}, "apartment_id": {strconv.FormatInt(apt1, 10)},
		"title": {"BDC Fee"}, "rule_kind": {"channel_markup"}, "channel_code": {"BDC"}, "adjustment_percent": {"15"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create rule = %d, want 303", rec.Code)
	}
	if got := latestOutboundRate(); got != 207000 {
		t.Fatalf("outbound rate after BDC +15%% rule = %d, want 207000", got)
	}

	// Edit rule via rule_id to +20% -> outbound payload updates to 216000!
	var ruleID int64
	_ = pool.QueryRow(ctx, `SELECT id FROM pms_pricing_rule WHERE owner_user_id = $1 AND title = 'BDC Fee'`, ownerID).Scan(&ruleID)
	if rec := post("/calendar/pricing/rule", url.Values{
		"_csrf": {"ok"}, "rule_id": {strconv.FormatInt(ruleID, 10)}, "apartment_id": {strconv.FormatInt(apt1, 10)},
		"title": {"BDC Fee"}, "rule_kind": {"channel_markup"}, "channel_code": {"BDC"}, "adjustment_percent": {"20"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit rule = %d, want 303", rec.Code)
	}
	if got := latestOutboundRate(); got != 216000 {
		t.Fatalf("outbound rate after BDC +20%% edit = %d, want 216000", got)
	}

	// 6. Route 5: Delete BDC rule -> outbound payload immediately reverts to 180000!
	if rec := post("/calendar/pricing/rule/"+strconv.FormatInt(ruleID, 10)+"/delete", url.Values{"_csrf": {"ok"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete rule = %d, want 303", rec.Code)
	}
	if got := latestOutboundRate(); got != 180000 {
		t.Fatalf("outbound rate after delete = %d, want 180000", got)
	}
}

// TestTimelineResolvesOTABadgesAndReassignmentChecksBothEndsPG covers the
// Calendar OTA badge fix (Booking.com -> BDC, Airbnb -> ABB, Direct -> Direct)
// and property-scoped RBAC enforcement on BOTH ends of unit reassignment.
func TestTimelineResolvesOTABadgesAndReassignmentChecksBothEndsPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var ownerID, memberID, apt1, apt2 int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('ota-own@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('ota-rec@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&memberID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Unit 1', 1, 'u1', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Unit 2', 1, 'u2', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt2)

	var resBDC, resABB, resDir int64
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at)
		VALUES ($1, 'channex', 'u-bdc', '2026-12-10', '2026-12-12', 'BDC Guest', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, apt1).Scan(&resBDC)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-bdc', 'Booking.com', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`, resBDC, ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at)
		VALUES ($1, 'channex', 'u-abb', '2026-12-13', '2026-12-15', 'ABB Guest', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, apt1).Scan(&resABB)
	_, _ = pool.Exec(ctx, `INSERT INTO reservation_external_source (reservation_id, owner_user_id, provider, external_booking_id, ota_name, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'bk-abb', 'Airbnb', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`, resABB, ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at)
		VALUES ($1, 'direct', 'u-dir', '2026-12-16', '2026-12-18', 'Direct Guest', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z') RETURNING id`, apt2).Scan(&resDir)

	bars, err := (&PGStore{Pool: pool}).LoadTimelineBars(ctx, ownerID, "2026-12-09", "2026-12-22")
	if err != nil || len(bars) != 3 {
		t.Fatalf("LoadTimelineBars = %+v err=%v", bars, err)
	}
	got := map[int64]string{}
	for _, b := range bars {
		got[b.ReservationID] = b.Channel
	}
	if got[resBDC] != "BDC" || got[resABB] != "ABB" || got[resDir] != "Direct" {
		t.Fatalf("channel badges = %+v, want BDC/ABB/Direct", got)
	}

	// Reception member scoped ONLY to apt2 MUST NOT be able to pull resBDC (on apt1) into apt2!
	depsScoped := CalendarDeps{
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
				Account:             session.Account{ID: memberID, Username: "ota-rec@ex.test", Role: "host"},
				Workspace:           session.Account{ID: ownerID, Username: "ota-own@ex.test", Role: "host"},
				WorkspaceBilling:    &session.BillingInfo{Loaded: true, Plan: "ultra", Status: "active"},
				WorkspaceRole:       team.RoleReception,
				AllowedApartmentIDs: []int64{apt2},
			}, nil
		},
		CSRF: func(http.ResponseWriter, *http.Request, time.Time) bool { return true },
	}
	form := url.Values{"_csrf": {"ok"}, "reservation_id": {strconv.FormatInt(resBDC, 10)}, "apartment_id": {strconv.FormatInt(apt2, 10)}}
	req := httptest.NewRequest(http.MethodPost, "/calendar/assign-unit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	AssignUnitHandler(depsScoped).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("scoped member pulling stay from unscoped source unit = %d, want 403", rec.Code)
	}
}
