package customers

// GET /admin, the operator console home (routes/admin_customers.admin_home,
// App/app/routes/admin_customers.py 25-40, template admin_home.html): what needs
// attention today. Read only; every figure comes from queries that already exist
// in Go (billingweb.OperatorQueue and GetPortfolio, Summary) or from ops.go.

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	billingweb "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/billing"
)

type homeProblem struct {
	Anchor, Title string
	Count         int64
}

type homeOverdue struct {
	ID, OwnerID       int64
	Number, Amount    string
	Late, CustomerStr string
}

type homePerson struct {
	ID    int64
	Name  string
	Date  string
	Link  string
	Plain string
}

type activationFunnel struct {
	Show             bool
	Signups          int64
	Verified         int64
	FirstProperty    int64
	CalendarOrStay   int64
	UbyPortConnected int64
	FirstRealGuest   int64
	PaidStandard     int64
	PaidMax          int64
}

type homeView struct {
	Today                         string
	Tabs                          [][]any
	BillingOn                     bool
	Stats                         [][]any
	Funnel                        activationFunnel
	Problems                      []homeProblem
	QueuesEmpty                   bool
	Overdue                       []homeOverdue
	Trials, Unverified, Ending    []homePerson
	OverdueColumns, TrialsColumns [][]any
	UnverifiedColumns             [][]any
	EndingColumns                 [][]any
}

func loadActivationFunnel(ctx context.Context, pool *pgxpool.Pool, at time.Time) (activationFunnel, error) {
	cutoff := at.UTC().AddDate(0, 0, -30).Format("2006-01-02T15:04:05")
	f := activationFunnel{Show: true}
	err := pool.QueryRow(ctx, `
		WITH cohort AS (
		  SELECT u.id, u.email_verified_at
		  FROM user_account u
		  WHERE COALESCE(u.signup_at, '') >= $1
		    AND u.role = 'host'
		)
		SELECT
		  COUNT(*),
		  COUNT(*) FILTER (WHERE COALESCE(TRIM(c.email_verified_at), '') <> ''),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM apartment a
		    WHERE a.owner_user_id = c.id AND a.archived_at IS NULL
		  )),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM ical_feed f
		    JOIN apartment a ON a.id = f.apartment_id
		    WHERE a.owner_user_id = c.id AND a.archived_at IS NULL AND f.active = 1
		  ) OR EXISTS (
		    SELECT 1 FROM reservation r
		    JOIN apartment a ON a.id = r.apartment_id
		    WHERE a.owner_user_id = c.id AND a.archived_at IS NULL AND r.status = 'active' AND r.source = 'manual'
		  )),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM apartment a
		    WHERE a.owner_user_id = c.id AND a.archived_at IS NULL AND a.active = 1
		      AND COALESCE(TRIM(a.uby_ws_user), '') <> ''
		      AND COALESCE(TRIM(a.uby_idub), '') <> ''
		  )),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM guest g
		    JOIN reservation r ON r.id = g.reservation_id
		    JOIN apartment a ON a.id = r.apartment_id
		    WHERE a.owner_user_id = c.id AND a.archived_at IS NULL AND g.archived_at IS NULL
		      AND COALESCE(r.source, '') <> 'demo'
		      AND LOWER(COALESCE(a.internal_name, '')) NOT LIKE '%(demo%'
		      AND (COALESCE(TRIM(g.filled_at), '') <> '' OR COALESCE(TRIM(g.surname), '') <> '')
		  )),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM billing_account b
		    WHERE b.owner_user_id = c.id AND b.status = 'active' AND b.plan = 'standard'
		  )),
		  COUNT(*) FILTER (WHERE EXISTS (
		    SELECT 1 FROM billing_account b
		    WHERE b.owner_user_id = c.id AND b.status = 'active' AND b.plan = 'max'
		  ))
		FROM cohort c`, cutoff,
	).Scan(
		&f.Signups, &f.Verified, &f.FirstProperty, &f.CalendarOrStay,
		&f.UbyPortConnected, &f.FirstRealGuest, &f.PaidStandard, &f.PaidMax,
	)
	return f, err
}

// nameOr is `display_name or fallback` in the template: an empty name falls back.
func nameOr(name *string, fallback string) string {
	if name != nil && *name != "" {
		return *name
	}
	return fallback
}

// HomeHandler serves GET /admin (admin_home).
func HomeHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		host, ok := requireAdmin(w, r, pool, getenv, at)
		if !ok {
			return
		}
		ctx := r.Context()
		day := pragueDay(at)
		queue, err := billingweb.OperatorQueue(ctx, pool, day)
		if err != nil {
			serverError(w, err)
			return
		}
		summary, err := Summary(ctx, pool, day)
		if err != nil {
			serverError(w, err)
			return
		}
		view := homeView{Today: day.Format("2006-01-02"), BillingOn: billingOn(getenv)}
		funnel, err := loadActivationFunnel(ctx, pool, at)
		if err != nil {
			serverError(w, err)
			return
		}
		view.Funnel = funnel
		lang := tr(hostweb.Lang(r))
		view.Tabs = adminTabs(lang, "today")
		if view.BillingOn {
			portfolio, err := billingweb.GetPortfolio(ctx, pool, day)
			if err != nil {
				serverError(w, err)
				return
			}
			view.Stats = [][]any{
				{"/admin/fakturace", moneyCZK(portfolio.MRRCZK * 100), lang.t("home.admin.mrr")},
				{"/admin/fakturace", moneyCZK(portfolio.ARRCZK * 100), lang.t("home.admin.arr")},
				{"/admin/customers?state=overdue", summary["overdue"], lang.t("customers.state.overdue")},
				{"/admin/customers?state=trialing", summary["trialing"], lang.t("home.admin.trialing")},
			}
		}
		ops, err := Ops(ctx, pool, getenv, at)
		if err != nil {
			serverError(w, err)
			return
		}
		review, err := ReviewAlertCount(ctx, pool)
		if err != nil {
			serverError(w, err)
			return
		}
		for _, p := range []homeProblem{
			{"ops-filings", lang.t("ops.filings.title"), ops.Filings},
			{"ops-filings", lang.t("ops.stuck.title"), ops.Stuck},
			{"ops-feeds", lang.t("ops.feeds.title"), ops.Feeds},
			{"ops-jobs", lang.t("ops.jobs.title"), ops.Jobs},
			{"ops-mail", lang.t("ops.mail.title"), ops.Mail},
			{"ops-alerts", lang.t("ops.alerts.title"), ops.Alerts},
			{"incidents", lang.t("incidents.review_title"), review},
		} {
			if p.Count != 0 {
				view.Problems = append(view.Problems, p)
			}
		}
		view.QueuesEmpty = len(queue.Overdue) == 0 && len(queue.TrialsEnding) == 0 &&
			len(queue.Unverified) == 0 && len(queue.Ending) == 0
		for _, inv := range queue.Overdue {
			view.Overdue = append(view.Overdue, homeOverdue{ID: inv.ID, OwnerID: inv.OwnerUserID, Number: inv.Number,
				Amount: moneyCZK(inv.TotalHaler), Late: lang.t("home.admin.days_late", "n", inv.DaysLate),
				CustomerStr: nameOr(inv.DisplayName, fmt.Sprint(inv.OwnerUserID))})
		}
		for _, row := range queue.TrialsEnding {
			trial := ""
			if row.TrialEndsAt != nil {
				trial = *row.TrialEndsAt
			}
			view.Trials = append(view.Trials, homePerson{ID: row.OwnerUserID, Name: nameOr(row.DisplayName, fmt.Sprint(row.OwnerUserID)),
				Date: fmtDate(trial), Link: fmt.Sprintf("/admin/customers/%d", row.OwnerUserID)})
		}
		for _, row := range queue.Unverified {
			view.Unverified = append(view.Unverified, homePerson{ID: row.ID, Name: nameOr(row.DisplayName, fmt.Sprint(row.ID)),
				Date: fmtDate(row.CreatedAt), Link: fmt.Sprintf("/admin/customers/%d", row.ID)})
		}
		for _, row := range queue.Ending {
			end := ""
			if row.PeriodEnd != nil {
				end = *row.PeriodEnd
			}
			view.Ending = append(view.Ending, homePerson{ID: row.OwnerUserID, Name: nameOr(row.DisplayName, fmt.Sprint(row.OwnerUserID)),
				Date: fmtDate(end), Link: fmt.Sprintf("/admin/customers/%d", row.OwnerUserID)})
		}
		view.OverdueColumns = [][]any{{lang.t("customers.invoice"), ""}, {lang.t("customers.amount"), "r"},
			{lang.t("home.admin.late"), ""}, {lang.t("home.admin.customer"), ""}}
		view.TrialsColumns = [][]any{{lang.t("home.admin.customer"), ""}, {lang.t("customers.trial_end"), ""}, {lang.t("home.admin.open"), ""}}
		view.UnverifiedColumns = [][]any{{lang.t("home.admin.customer"), ""}, {lang.t("customers.created"), ""}, {lang.t("home.admin.open"), ""}}
		view.EndingColumns = [][]any{{lang.t("home.admin.customer"), ""}, {lang.t("customers.period_end"), ""}}
		p := layout.Page{Title: lang.t("home.admin.title"), Nav: "admin", BodyKind: "list", V2: true, AdminWorkspace: true}
		if err := layout.Render(w, r, layout.Env{Pool: pool, Getenv: getenv, Now: at}, host, p, pages, "admin_home", view); err != nil {
			serverError(w, err)
		}
	}
}
