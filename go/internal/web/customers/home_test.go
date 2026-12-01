package customers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	billingweb "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/billing"
)

// Tests of GET /admin (brief 1593), over the golden seed (today 2026-11-13). The
// counts behind its "System problems" list are tested in ops_test.go.

// homeMux serves GET /admin over the golden seed.
func homeMux(t *testing.T, billing bool) (*http.ServeMux, *pgxpool.Pool) {
	t.Helper()
	g := loadGolden(t)
	pool := dbPool(t)
	seed(t, pool, g)
	base := testGetenv(g.Versions)
	getenv := func(k string) string {
		if k == "UBYHOST_BILLING_ENABLED" && billing {
			return "1"
		}
		return base(k)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /admin", HomeHandler(pool, getenv, func() time.Time { return testNow }))
	return mux, pool
}

func homeLines(t *testing.T, mux *http.ServeMux, lang string) string {
	t.Helper()
	rec := serve(t, mux, call{method: "GET", path: "/admin", lang: lang, payload: map[string]any{"uid": 1, "sv": 1}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %.200s", rec.Code, rec.Body.String())
	}
	return strings.Join(visibleLines(rec.Body.String()), "\n")
}

func wantLines(t *testing.T, page string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(page, l) {
			t.Errorf("page lacks %q", l)
		}
	}
}

// TestHomePage: the console home over the golden seed (today 2026-11-13).
func TestHomePage(t *testing.T) {
	mux, pool := homeMux(t, true)
	page := homeLines(t, mux, "en")
	wantLines(t, page,
		"Operator", "console", "What needs attention today (2026-11-13).",
		// The four stats: MRR and ARR through money_czk, then the overdue and trialing counts of summary().
		"MRR", "ARR", "Overdue", "On trial",
		"<a href=/admin/customers?state=overdue>", "<a href=/admin/customers?state=trialing>",
		// System problems: no job has a success on record (14 late jobs) and the seeded mail was never sent.
		"System problems", "Background jobs", "E-mail problems",
		"<a href=/admin/operations#ops-jobs>", "<a href=/admin/operations#ops-mail>",
		"Overdue invoices", "Trials ending within 7 days", "Unverified signups", "Ending at renewal",
		// Trials ending 13 to 20 November: customers 14, 6 (Eve), 4 and 15 (Milan); 14 and 4 have no name,
		// so the page prints their id. Unverified sign-ups: customer 4 also falls back to its id.
		"Eve Ending", "16.11.2026", "Milan Ending Edge", "20.11.2026", "<a href=/admin/customers/14>", "14.11.2026",
		"<a href=/admin/customers/4>\n4",
		// Hugo cancels at the end of his period.
		"Hugo Canceling", "01.12.2026",
		// An overdue invoice of Gina.
		"Gina Overdue", "<a href=/admin/fakturace/",
	)
	// Portfolio MRR and ARR are whole CZK crowns, whereas moneyCZK expects haler.
	p, err := billingweb.GetPortfolio(context.Background(), pool, time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	wantLines(t, page, moneyCZK(p.MRRCZK*100), moneyCZK(p.ARRCZK*100))
	if strings.Contains(page, "All clear") {
		t.Error("the page claims all is clear")
	}
	// Czech.
	cs := homeLines(t, mux, "cs")
	wantLines(t, cs, "Konzole", "operátora", "Co dnes potřebuje pozornost (2026-11-13).", "Problémy systému", "Faktury po splatnosti")
	// Billing off: no stats, and the neutral banner of customers.billing_off.
	mux, _ = homeMux(t, false)
	off := homeLines(t, mux, "en")
	if strings.Contains(off, "MRR") || !strings.Contains(off, "Billing is switched off.") {
		t.Errorf("billing off page: %s", off)
	}
}

// TestHomePageNeedsAdmin: Python's _require_admin on GET /admin.
func TestHomePageNeedsAdmin(t *testing.T) {
	mux, _ := homeMux(t, true)
	rec := serve(t, mux, call{method: "GET", path: "/admin", lang: "en"})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next=/admin" {
		t.Fatalf("signed out: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = serve(t, mux, call{method: "GET", path: "/admin", lang: "en", payload: map[string]any{"uid": 7, "sv": 1}})
	if rec.Code != http.StatusForbidden || rec.Body.String() != "Administrators only." {
		t.Fatalf("host: %d %q", rec.Code, rec.Body.String())
	}
}

// TestHomePageHidesEmptyQueuesAndShowsAllClear verifies that empty action queues
// are omitted rather than rendered as repeated "None" sections.
func TestHomePageHidesEmptyQueuesAndShowsAllClear(t *testing.T) {
	mux, pool := homeMux(t, true)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "DELETE FROM platform_invoice"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE billing_account SET trial_ends_at = NULL, status = 'active', cancel_at_period_end = 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE user_account SET email_verified_at = '2026-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	rec := serve(t, mux, call{method: "GET", path: "/admin", lang: "en", payload: map[string]any{"uid": 1, "sv": 1}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, hidden := range []string{`id="queue-overdue"`, `id="queue-trials"`, `id="queue-unverified"`, `id="queue-ending"`} {
		if strings.Contains(body, hidden) {
			t.Errorf("empty queue %s should not render", hidden)
		}
	}
	if !strings.Contains(body, `id="queues-clear"`) && !strings.Contains(body, `id="today-clear"`) {
		t.Errorf("expected calm all-clear card when all queues are empty")
	}
}

// TestDetailPageHasUniqueAssignPlanIDAndTypedControls verifies the facelift
// structure on GET /admin/customers/{user_id}.
func TestDetailPageHasUniqueAssignPlanIDAndTypedControls(t *testing.T) {
	g := loadGolden(t)
	pool := dbPool(t)
	seed(t, pool, g)
	base := testGetenv(g.Versions)
	getenv := func(k string) string {
		if k == "UBYHOST_BILLING_ENABLED" {
			return "1"
		}
		return base(k)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /admin/customers/{user_id}", DetailHandler(pool, getenv, func() time.Time { return testNow }))

	// Customer 2 has an active subscription: typed controls, collapsible history, Danger Zone.
	rec := serve(t, mux, call{method: "GET", path: "/admin/customers/2", lang: "en", payload: map[string]any{"uid": 1, "sv": 1}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`name="field" value="plan"`,
		`name="field" value="billing_interval"`,
		`name="field" value="apartments"`,
		`name="field" value="addon_ttlock"`,
		`name="field" value="addon_whitelabel"`,
		`class="ui-section-card admin-disclosure"`,
		`class="ui-section-card admin-danger-card"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail page (sub) missing %q", want)
		}
	}

	// Customer 11 has no subscription yet: Assign Plan card has unique id="assign-plan".
	recNoSub := serve(t, mux, call{method: "GET", path: "/admin/customers/11", lang: "en", payload: map[string]any{"uid": 1, "sv": 1}})
	if recNoSub.Code != http.StatusOK {
		t.Fatalf("status %d", recNoSub.Code)
	}
	bodyNoSub := recNoSub.Body.String()
	if strings.Count(bodyNoSub, `id="assign-plan"`) != 1 {
		t.Errorf("expected exactly one id=\"assign-plan\", got %d", strings.Count(bodyNoSub, `id="assign-plan"`))
	}
	if !strings.Contains(bodyNoSub, `id="assign-plan-select"`) {
		t.Errorf("detail page (no sub) missing id=\"assign-plan-select\"")
	}
}

func TestHomeTemplateUnverifiedFallbackAndQueues(t *testing.T) {
	empty := ""
	if got := nameOr(nil, fmt.Sprint(4)); got != "4" {
		t.Fatalf("nameOr(nil, 4) = %q, want 4", got)
	}
	if got := nameOr(&empty, fmt.Sprint(4)); got != "4" {
		t.Fatalf("nameOr(empty, 4) = %q, want 4", got)
	}

	renderHome := func(v homeView) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/admin?lang=en", nil)
		rec := httptest.NewRecorder()
		env := layout.Env{Getenv: func(string) string { return "" }, Now: testNow}
		p := layout.Page{Title: "Operator console", Nav: "admin", BodyKind: "list", V2: true, AdminWorkspace: true}
		if err := layout.RenderPinnedCSRF(rec, req, env, nil, p, pages, "admin_home", v); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String()
	}

	lang := tr("en")
	partial := renderHome(homeView{
		Today:       "2026-11-13",
		BillingOn:   true,
		QueuesEmpty: false,
		Unverified: []homePerson{{
			ID:   4,
			Name: nameOr(nil, fmt.Sprint(4)),
			Date: "01.09.2026",
			Link: "/admin/customers/4",
		}},
		UnverifiedColumns: [][]any{{lang.t("home.admin.customer"), ""}, {lang.t("customers.created"), ""}, {lang.t("home.admin.open"), ""}},
	})
	for _, want := range []string{
		`id="queue-overdue"`, `id="queue-trials"`, `id="queue-unverified"`, `id="queue-ending"`,
		`<a data-turbo="false" href="/admin/customers/4">4</a>`,
		`<p class="ui-sub">` + lang.t("home.admin.queue.none") + `</p>`,
	} {
		if !strings.Contains(partial, want) {
			t.Errorf("partial queues body lacks %q", want)
		}
	}
	if strings.Contains(partial, `href="/admin/customers/4"></a>`) {
		t.Errorf("nameless unverified signup rendered blank link text")
	}

	allClear := renderHome(homeView{Today: "2026-11-13", BillingOn: true, QueuesEmpty: true})
	for _, hidden := range []string{`id="queue-overdue"`, `id="queue-trials"`, `id="queue-unverified"`, `id="queue-ending"`} {
		if strings.Contains(allClear, hidden) {
			t.Errorf("all-clear page should omit %s", hidden)
		}
	}
	if !strings.Contains(allClear, `id="today-clear"`) {
		t.Errorf("all-clear page should render today-clear")
	}
}

func TestAdminActivationFunnelRender(t *testing.T) {
	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"cs", []string{`id="admin-activation-funnel"`, "Aktivační trychtýř", "Posledních 30 dní", "Registrace", "Ověřený e-mail", "První ubytování", "Kalendář nebo pobyt", "Propojený UbyPort", "První reálný host", "Placený Standard", "Placený Max"}},
		{"en", []string{`id="admin-activation-funnel"`, "Activation funnel", "Last 30 days", "Signups", "Verified email", "First property", "Calendar or stay", "UbyPort connected", "First real guest", "Paid Standard", "Paid Max"}},
		{"vi", []string{`id="admin-activation-funnel"`, "Phễu kích hoạt", "30 ngày qua", "Đăng ký mới", "Đã xác minh email", "Chỗ ở đầu tiên", "Lịch hoặc lượt lưu trú", "Đã kết nối UbyPort", "Khách thực đầu tiên", "Gói Standard trả phí", "Gói Max trả phí"}},
	} {
		req := httptest.NewRequest(http.MethodGet, "/admin?lang="+tc.lang, nil)
		rec := httptest.NewRecorder()
		env := layout.Env{Getenv: func(string) string { return "" }, Now: testNow}
		p := layout.Page{Title: "Operator console", Nav: "admin", BodyKind: "list", V2: true, AdminWorkspace: true}
		v := homeView{
			Today:       "2026-11-13",
			BillingOn:   true,
			QueuesEmpty: true,
			Funnel: activationFunnel{
				Show:             true,
				Signups:          12,
				Verified:         10,
				FirstProperty:    8,
				CalendarOrStay:   6,
				UbyPortConnected: 5,
				FirstRealGuest:   4,
				PaidStandard:     3,
				PaidMax:          1,
			},
		}
		if err := layout.RenderPinnedCSRF(rec, req, env, nil, p, pages, "admin_home", v); err != nil {
			t.Fatalf("%s render: %v", tc.lang, err)
		}
		body := rec.Body.String()
		for _, w := range tc.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s funnel missing %q", tc.lang, w)
			}
		}
		if strings.Contains(body, "—") {
			t.Errorf("%s funnel contains forbidden em dash", tc.lang)
		}
	}
}
