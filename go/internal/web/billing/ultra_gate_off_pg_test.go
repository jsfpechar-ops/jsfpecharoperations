package billingweb

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// With UBYHOST_ULTRA_ENABLED unset, /predplatne shows only Standard and Max,
// and no request can order or move a host onto Ultra. The PMS and public
// Ultra flags are on here on purpose: they must not open Ultra on their own.
func TestUltraDarkBillingPagesAndOrdersPG(t *testing.T) {
	pool := testPool(t)
	seedUsers(t, pool)
	t.Setenv("UBYHOST_OPERATOR_NAME", "Operator s.r.o.")
	t.Setenv("UBYHOST_OPERATOR_ADDRESS", "Seat 1, Praha")
	t.Setenv("UBYHOST_OPERATOR_ICO", "27082440")
	t.Setenv("UBYHOST_BILLING_IBAN", "CZ6508000000192000145399")
	t.Setenv("UBYHOST_BILLING_BANK_ACCOUNT", "19-2000145399/0800")
	dark := testMux(pool, testEnvMap(map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"}))

	ultraName := catalog.T("en", "billing.plan.name.ultra", nil)
	trialLine := catalog.T("en", "billing.order.ultra_starts_now_ends_trial", nil)
	startLine := catalog.T("en", "billing.order.ultra_starts_now", nil)

	seedAccount(t, pool, 1, "trialing", "", "")
	body := do(t, dark, "GET", "/predplatne?plan=ultra&interval=month", nil, "host1", false).Body.String()
	for _, banned := range []string{`value="ultra"`, "data-ultra-start", ultraName, trialLine, startLine} {
		if strings.Contains(body, banned) {
			t.Errorf("dark plan page shows %q", banned)
		}
	}
	for _, want := range []string{`value="standard"`, `value="max"`, "data-billing-order"} {
		if !strings.Contains(body, want) {
			t.Errorf("dark plan page lacks %q: Standard and Max must stay", want)
		}
	}

	rec := do(t, dark, "POST", "/predplatne", orderForm(map[string]string{"plan": "ultra", "billing_interval": "month"}), "host1", false)
	if rec.Code == http.StatusSeeOther {
		t.Fatalf("dark order POST for Ultra was accepted: %s", rec.Header().Get("Location"))
	}
	if got := queryString(t, pool, `SELECT COALESCE(plan, '') || ' ' || status FROM billing_account WHERE owner_user_id = 1`); got != " trialing" {
		t.Fatalf("refused Ultra order changed the account: %q", got)
	}
	if got := queryString(t, pool, `SELECT COUNT(*)::text FROM platform_invoice WHERE owner_user_id = 1`); got != "0" {
		t.Fatalf("refused Ultra order issued %s invoices", got)
	}

	rec = do(t, dark, "POST", "/predplatne/zmena", url.Values{"field": {"plan"}, "value": {"ultra"}, "confirm": {"1"}}, "host1", false)
	if loc := location(t, rec); loc.Query().Get("err") == "" {
		t.Fatalf("dark plan change to Ultra was not refused: %s", rec.Header().Get("Location"))
	}
	if got := queryString(t, pool, `SELECT COALESCE(plan, '') FROM billing_account WHERE owner_user_id = 1`); got != "" {
		t.Fatalf("refused plan change set plan=%q", got)
	}

	// A paused host (the other orderable state) gets the same refusal.
	seedAccount(t, pool, 2, "paused", "", "")
	rec = do(t, dark, "POST", "/predplatne", orderForm(map[string]string{"plan": "ultra", "billing_interval": "year"}), "host2", false)
	if rec.Code == http.StatusSeeOther {
		t.Fatalf("paused host ordered Ultra with the gate off: %s", rec.Header().Get("Location"))
	}
	if got := queryString(t, pool, `SELECT COALESCE(plan, '') || ' ' || status FROM billing_account WHERE owner_user_id = 2`); got != " paused" {
		t.Fatalf("paused host's account changed: %q", got)
	}
}
