package billingweb

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestUltraCheckoutAndUpgradeEligibilityPG(t *testing.T) {
	pool := testPool(t)
	seedUsers(t, pool)
	t.Setenv("UBYHOST_OPERATOR_NAME", "Operator s.r.o.")
	t.Setenv("UBYHOST_BILLING_IBAN", "CZ6508000000192000145399")
	t.Setenv("UBYHOST_BILLING_BANK_ACCOUNT", "19-2000145399/0800")

	// Host 1: trialing with no plan yet. Host 2: active on max/year.
	seedAccount(t, pool, 1, "trialing", "", "")
	seedAccount(t, pool, 2, "active", "max", "year")
	mustExec(t, pool, `UPDATE billing_account SET period_start = '2026-04-01', period_end = '2027-03-31',
		buyer_name = 'Buyer s.r.o.', buyer_street = 'Hlavní 1', buyer_city = 'Praha', buyer_zip = '11000', buyer_email = 'b@example.test'
		WHERE owner_user_id = 2`)

	// 1. Flag OFF (UBYHOST_ULTRA_PUBLIC=0, non-pilot): Ultra MUST be hidden in prefill
	// and rejected at POST /predplatne and POST /predplatne/zmena with ZERO DB/invoice side effects.
	offEnv := testEnvMap(map[string]string{
		"UBYHOST_ULTRA_PUBLIC": "0",
		"UBYHOST_PMS_ENABLED":  "0",
	})
	muxOff := testMux(pool, offEnv)

	recGetOff := do(t, muxOff, http.MethodGet, "/predplatne?plan=ultra", nil, "host1", false)
	if recGetOff.Code != http.StatusOK {
		t.Fatalf("GET /predplatne flag-off = %d, want 200", recGetOff.Code)
	}
	if strings.Contains(recGetOff.Body.String(), `value="ultra"`) {
		t.Fatal("GET /predplatne exposed Ultra option while UBYHOST_ULTRA_PUBLIC=0")
	}

	recOrderOff := do(t, muxOff, http.MethodPost, "/predplatne", orderForm(map[string]string{"plan": "ultra", "billing_interval": "month"}), "host1", false)
	if recOrderOff.Code != http.StatusBadRequest {
		t.Fatalf("POST /predplatne plan=ultra flag-off = %d, want 400", recOrderOff.Code)
	}
	if got := queryString(t, pool, `SELECT COALESCE(plan, '') FROM billing_account WHERE owner_user_id = 1`); got != "" {
		t.Fatalf("flag-off rejected order still mutated plan=%q", got)
	}
	var invCount int
	if err := pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM platform_invoice WHERE owner_user_id = 1`).Scan(&invCount); err != nil {
		t.Fatal(err)
	}
	if invCount != 0 {
		t.Fatalf("flag-off rejected order created %d invoices, want 0", invCount)
	}

	recChgOff := do(t, muxOff, http.MethodPost, "/predplatne/zmena", url.Values{"field": {"plan"}, "value": {"ultra"}, "confirm": {"1"}}, "host2", false)
	if recChgOff.Code != http.StatusSeeOther || location(t, recChgOff).Query().Get("err") == "" {
		t.Fatalf("flag-off plan change to ultra not rejected: code=%d loc=%q", recChgOff.Code, recChgOff.Header().Get("Location"))
	}
	if got := queryString(t, pool, `SELECT plan FROM billing_account WHERE owner_user_id = 2`); got != "max" {
		t.Fatalf("flag-off plan change mutated plan to %q, want max", got)
	}

	// 2. Flag ON (UBYHOST_ULTRA_PUBLIC=1): prefill, quote, order, upgrade, and invoice ALL succeed!
	onEnv := testEnvMap(map[string]string{
		"UBYHOST_ULTRA_PUBLIC": "1",
		"UBYHOST_PMS_ENABLED":  "1", "UBYHOST_ULTRA_ENABLED": "1",
	})
	muxOn := testMux(pool, onEnv)

	recGetOn := do(t, muxOn, http.MethodGet, "/predplatne?plan=ultra&interval=month", nil, "host1", false)
	if recGetOn.Code != http.StatusOK || !strings.Contains(recGetOn.Body.String(), `value="ultra" checked`) || !strings.Contains(recGetOn.Body.String(), "300") {
		t.Fatalf("flag-on GET /predplatne?plan=ultra did not prefill ultra with 300 Kc quote (code=%d)", recGetOn.Code)
	}

	recOrderOn := do(t, muxOn, http.MethodPost, "/predplatne", orderForm(map[string]string{"plan": "ultra", "billing_interval": "month"}), "host1", false)
	if recOrderOn.Code != http.StatusSeeOther {
		t.Fatalf("flag-on POST /predplatne plan=ultra = %d, want 303", recOrderOn.Code)
	}
	if got := queryString(t, pool, `SELECT plan FROM billing_account WHERE owner_user_id = 1`); got != "ultra" {
		t.Fatalf("flag-on order plan = %q, want ultra", got)
	}

	recPrev := do(t, muxOn, http.MethodPost, "/predplatne/zmena", url.Values{"field": {"plan"}, "value": {"ultra"}}, "host2", false)
	if recPrev.Code != http.StatusOK || !strings.Contains(recPrev.Body.String(), `data-billing-preview=`) {
		t.Fatalf("flag-on upgrade preview failed: code=%d", recPrev.Code)
	}
	recConf := do(t, muxOn, http.MethodPost, "/predplatne/zmena", url.Values{"field": {"plan"}, "value": {"ultra"}, "confirm": {"1"}}, "host2", false)
	if recConf.Code != http.StatusSeeOther {
		t.Fatalf("flag-on upgrade confirm = %d, want 303", recConf.Code)
	}
	if got := queryString(t, pool, `SELECT plan FROM billing_account WHERE owner_user_id = 2`); got != "ultra" {
		t.Fatalf("flag-on upgrade plan = %q, want ultra", got)
	}
	var host2Invs int
	if err := pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM platform_invoice WHERE owner_user_id = 2`).Scan(&host2Invs); err != nil {
		t.Fatal(err)
	}
	if host2Invs == 0 {
		t.Fatal("expected supplementary invoice after active max -> ultra upgrade")
	}
}
