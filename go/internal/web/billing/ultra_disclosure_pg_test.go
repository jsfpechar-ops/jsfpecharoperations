package billingweb

import (
	"strings"
	"testing"
)

// TestUltraOrderDisclosureAndStartDatePG checks the pre-submit Ultra disclosure
// on the plan page and then submits the order through the form. A paid Ultra
// order starts today and ends an active trial, so the account and invoice must
// match that, not the trial end.
func TestUltraOrderDisclosureAndStartDatePG(t *testing.T) {
	pool := testPool(t)
	seedUsers(t, pool)
	t.Setenv("UBYHOST_OPERATOR_NAME", "Operator s.r.o.")
	t.Setenv("UBYHOST_OPERATOR_ADDRESS", "Seat 1, Praha")
	t.Setenv("UBYHOST_OPERATOR_ICO", "27082440")
	t.Setenv("UBYHOST_BILLING_IBAN", "CZ6508000000192000145399")
	t.Setenv("UBYHOST_BILLING_BANK_ACCOUNT", "19-2000145399/0800")
	mux := testMux(pool, testEnvMap(map[string]string{"UBYHOST_ULTRA_PUBLIC": "1", "UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}))

	trialText := catalog.T("en", "billing.order.ultra_starts_now_ends_trial", nil)
	startText := catalog.T("en", "billing.order.ultra_starts_now", nil)
	submitText := catalog.T("en", "billing.order.submit", nil)

	seedAccount(t, pool, 1, "trialing", "", "")
	mustExec(t, pool, `UPDATE billing_account SET trial_ends_at = '2026-11-20T10:00:00+00:00' WHERE owner_user_id = 1`)
	body := do(t, mux, "GET", "/predplatne?plan=ultra&interval=month", nil, "host1", false).Body.String()
	if !strings.Contains(body, `data-ultra-start`) || !strings.Contains(body, trialText) {
		t.Fatal("trialing plan page lacks the Ultra trial disclosure")
	}
	if strings.Contains(body, startText) {
		t.Error("trialing plan page shows the non-trial Ultra line")
	}
	if i, j := strings.Index(body, trialText), strings.Index(body, submitText); i < 0 || j < 0 || i > j {
		t.Errorf("Ultra disclosure must come before the submit button (disclosure %d, submit %d)", i, j)
	}

	rec := do(t, mux, "POST", "/predplatne", orderForm(map[string]string{"plan": "ultra", "billing_interval": "month"}), "host1", false)
	loc := location(t, rec)
	want := catalog.T("en", "billing.order.done_now", map[string]any{"date": "13.11.2026"})
	if rec.Code != 303 || loc.Query().Get("msg") != want {
		t.Fatalf("ultra order: %d %s (want msg %q)", rec.Code, rec.Header().Get("Location"), want)
	}
	if got := queryString(t, pool, `SELECT status || ' ' || plan || ' ' || billing_interval || ' ' || period_start || ' ' || period_end || ' ' || COALESCE(trial_ends_at, '-')
		FROM billing_account WHERE owner_user_id = 1`); got != "active ultra month 2026-11-13 2026-12-12 -" {
		t.Errorf("account after ultra order from trial: %s", got)
	}
	if got := queryString(t, pool, `SELECT COUNT(*)::text FROM platform_invoice WHERE owner_user_id = 1`); got != "1" {
		t.Errorf("ultra order issued %s invoices, want 1", got)
	}

	seedAccount(t, pool, 2, "paused", "", "")
	body = do(t, mux, "GET", "/predplatne?plan=ultra&interval=month", nil, "host2", false).Body.String()
	if !strings.Contains(body, startText) {
		t.Error("paused plan page lacks the Ultra start-now disclosure")
	}
	if strings.Contains(body, trialText) {
		t.Error("paused plan page mentions a trial that does not exist")
	}
}
