package customers

import (
	"testing"
)

// With UBYHOST_ULTRA_ENABLED unset, operators cannot put a host on Ultra either:
// both the assign-plan and plan-change actions refuse it before any write.
func TestUltraDarkAdminPlanActionsRefuseUltra(t *testing.T) {
	mux, pool := billingWorld(t)
	plans := func() string {
		return actRows(t, pool, "SELECT owner_user_id || ':' || COALESCE(plan, '') || ':' || status FROM billing_account ORDER BY owner_user_id")
	}
	before := plans()
	top := maxAuditID(t, pool)
	for path, form := range map[string]string{
		"/admin/customers/11/priradit": assignForm(map[string]string{"plan": "ultra"}),
		"/admin/customers/12/plan":     "field=plan&value=ultra&confirm=1",
	} {
		_, _, msg, _ := flashOf(t, actServe(t, mux, actCall{path: path, form: form, uid: 1, sv: 1, lang: "en"}))
		if msg != "" {
			t.Errorf("%s: dark Ultra request reported success: %q", path, msg)
		}
	}
	if after := plans(); after != before {
		t.Errorf("dark Ultra requests changed accounts:\nbefore %s\nafter  %s", before, after)
	}
	if got := actAudit(t, pool, top); got != "[]" {
		t.Errorf("dark Ultra requests wrote audit rows: %s", got)
	}
}
