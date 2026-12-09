// Package hostweb serves GET / (brief 1751).
package hostweb

import (
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	hw "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ical"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/auth"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/public"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/welcomeback"
)

//go:embed i18n.json
var dashJSON []byte

//go:embed templates/*.tmpl
var dashFS embed.FS

var dashStrings = hw.Load(dashJSON)

// dashFuncs are the dashboard's own helpers: what the overview prints about a
// stay (label, guest count, date range, demo and missing-guest state).
var dashFuncs = template.FuncMap{
	"dash_label":          dashLabel,
	"dash_guest_label":    rowGuestLabel,
	"dash_guests":         dashGuests,
	"dash_first":          dashFirst,
	"dash_range":          fmtDateRange,
	"stay_range":          stayRange,
	"dash_not_registered": dashNotRegistered,
	"dash_is_demo":        dashIsDemo,
	"journey_strip":       stays.RenderJourneyStrip,
	"journey_summary":     stays.RenderJourneySummary,
	"cal_prop_href":       calPropHref,
	"cal_prop_id":         calPropID,
	"bar_meta":            barMeta,
	"bar_display_label":   barDisplayLabel,
	"dash_short_date":     dashShortDate,
}

var dashTemplates = layout.MustParseFuncs(dashStrings, dashFuncs, dashFS, "templates/*.tmpl")

// dashboardPage wraps DashboardData with view state for Briefs 2089-2090 and B8.
type dashboardPage struct {
	DashboardData
	Cal              calPageView
	DesktopWindow    string
	DesktopRows      []desktopStayRow
	PropertyRails    []propertyRail
	TotalActiveProps int
	Launchpad        LaunchpadState
	Celebration      *CelebrationBanner
	HasPMS           bool
	UltraToday       UltraTodayView
}

// LaunchpadMilestone is one of the 4 real-world activation milestones on /.
type LaunchpadMilestone struct {
	ID   string // "property", "calendar", "guest", "police"
	Done bool
	URL  string
}

// LaunchpadState is the 4-milestone activation launchpad shown when >= 1 apartment
// exists, not all 4 milestones are done, and onboarding is not dismissed.
type LaunchpadState struct {
	Show       bool
	Milestones []LaunchpadMilestone
	Done       int
	Total      int
	Next       *LaunchpadMilestone
}

// CelebrationBanner is a one-time calm green milestone banner shown on /,
// dismissed via POST /celebrations/dismiss.
type CelebrationBanner struct {
	Kind      string // "first_guest" or "first_receipt"
	Milestone int    // 1 for first_guest, 2 for first_receipt
}

type activationFacts struct {
	ManualStays     int64
	RealGuests      int64
	PoliceConnected int64
	AcceptedFilings int64
	LastCelebrated  int
}

func buildLaunchpad(apartments []apartmentRow, feedCount int, dismissed bool, facts activationFacts) LaunchpadState {
	if len(apartments) == 0 {
		return LaunchpadState{}
	}
	firstID := apartments[0].ID
	idStr := fmtInt64(firstID)
	milestones := []LaunchpadMilestone{
		{ID: "property", Done: true, URL: "/apartments/" + idStr},
		{ID: "calendar", Done: feedCount > 0 || facts.ManualStays > 0, URL: "/apartments/" + idStr + "/setup/calendar"},
		{ID: "guest", Done: facts.RealGuests > 0, URL: "/apartments/" + idStr + "/setup/guest_link"},
		{ID: "police", Done: facts.PoliceConnected > 0, URL: "/apartments/" + idStr + "/setup/police"},
	}
	done := 0
	var next *LaunchpadMilestone
	for i := range milestones {
		if milestones[i].Done {
			done++
		} else if next == nil {
			next = &milestones[i]
		}
	}
	return LaunchpadState{
		Show:       !dismissed && done < len(milestones),
		Milestones: milestones,
		Done:       done,
		Total:      len(milestones),
		Next:       next,
	}
}

func pickCelebrationBanner(facts activationFacts) *CelebrationBanner {
	if facts.AcceptedFilings > 0 && facts.LastCelebrated < 2 {
		return &CelebrationBanner{Kind: "first_receipt", Milestone: 2}
	}
	if facts.RealGuests > 0 && facts.LastCelebrated < 1 {
		return &CelebrationBanner{Kind: "first_guest", Milestone: 1}
	}
	return nil
}

func loadLaunchpadAndCelebration(ctx context.Context, pool *pgxpool.Pool, owner int64, data DashboardData) (LaunchpadState, *CelebrationBanner, error) {
	if len(data.Apartments) == 0 {
		return LaunchpadState{}, nil, nil
	}
	var facts activationFacts
	var lastCelRaw string
	err := pool.QueryRow(ctx,
		`SELECT
		   (SELECT COUNT(*) FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		      WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		        AND r.status = 'active' AND r.source = 'manual'),
		   (SELECT COUNT(*) FROM guest g
		      JOIN reservation r ON r.id = g.reservation_id
		      JOIN apartment a ON a.id = r.apartment_id
		      WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		        AND g.archived_at IS NULL
		        AND COALESCE(r.source, '') <> 'demo'
		        AND LOWER(COALESCE(a.internal_name, '')) NOT LIKE '%(demo%'
		        AND (COALESCE(TRIM(g.filled_at), '') <> '' OR COALESCE(TRIM(g.surname), '') <> '')),
		   (SELECT COUNT(*) FROM apartment a
		      WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		        AND a.active = 1
		        AND COALESCE(TRIM(a.uby_ws_user), '') <> ''
		        AND COALESCE(TRIM(a.uby_idub), '') <> ''),
		   (SELECT COUNT(*) FROM submission s
		      JOIN apartment a ON a.id = s.apartment_id
		      WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		        AND LOWER(COALESCE(a.internal_name, '')) NOT LIKE '%(demo%'
		        AND s.state IN ('ok', 'ok_duplicate', 'partial')),
		   COALESCE((SELECT value FROM settings WHERE key = $2), '0')`,
		owner, "celebration_"+fmtInt64(owner),
	).Scan(&facts.ManualStays, &facts.RealGuests, &facts.PoliceConnected, &facts.AcceptedFilings, &lastCelRaw)
	if err != nil {
		return LaunchpadState{}, nil, err
	}
	if n, err := strconv.Atoi(strings.TrimSpace(lastCelRaw)); err == nil {
		facts.LastCelebrated = n
	}
	return buildLaunchpad(data.Apartments, data.FeedCount, data.Onboarding.Dismissed, facts), pickCelebrationBanner(facts), nil
}

func dashShortDate(lang, iso string) string {
	t, ok := pyDay(iso)
	if !ok {
		return iso
	}
	return stayRange(lang, t.Format("2006-01-02"), t.Format("2006-01-02"))
}

func calPropHref(apts []apartmentRow, name string) string {
	for _, a := range apts {
		if a.Name == name && a.Active {
			return "/?cal_view=calendar&cal_property=" + fmtInt64(a.ID)
		}
	}
	return "/?cal_view=auto"
}

func fmtInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// dashLabel is the stay's name as the list prints it.
func dashLabel(r stays.Reservation) string { return stayLabel(r) }

// rowGuestLabel returns the guest-facing label for a dashboard row or rail card,
// preferring the lead guest's name or reservation summary so we never duplicate
// the property name right next to the Property column.
func rowGuestLabel(r stays.Row) string {
	for _, g := range r.Progress.Guests {
		name := strings.TrimSpace(strings.TrimSpace(g.FirstName) + " " + strings.TrimSpace(g.Surname))
		if name != "" {
			return name
		}
	}
	if s := strings.TrimSpace(r.Reservation.Summary); s != "" && !blockedLabel(s) {
		return s
	}
	switch strings.ToLower(strings.TrimSpace(r.Reservation.Source)) {
	case "airbnb":
		return "Airbnb"
	case "booking":
		return "Booking.com"
	case "vrbo":
		return "Vrbo"
	case "expedia":
		return "Expedia"
	default:
		return stayLabel(r.Reservation)
	}
}

// dashGuests is progress.expected when set, otherwise the guests on the stay.
func dashGuests(p stays.Progress) int {
	if p.Expected != nil {
		return *p.Expected
	}
	return len(p.Guests)
}

// dashFirst is stay_label[:1] | upper, the avatar letter.
func dashFirst(label string) string {
	for _, r := range label {
		return strings.ToUpper(string(r))
	}
	return ""
}

// dashNotRegistered is progress.not_registered, 0 when unknown.
func dashNotRegistered(p stays.Progress) int {
	if p.NotRegistered == nil {
		return 0
	}
	return *p.NotRegistered
}

// dashIsDemo is demo.is_demo_stay's name/source test.
func dashIsDemo(name, source string) bool {
	return strings.Contains(strings.ToLower(name), "(demo)") || source == "demo"
}

// DashboardHandler serves GET /.
func DashboardHandler(pool *pgxpool.Pool, getenv func(string) string, lookupEnv func(string) (string, bool), now func() time.Time) http.HandlerFunc {
	deps := public.Deps{Getenv: getenv, SignedIn: func(r *http.Request) bool {
		c, err := r.Cookie(session.CookieName)
		if err != nil || c.Value == "" || pool == nil {
			return false
		}
		h, err := session.Load(r.Context(), pool, c.Value, now(), getenv)
		return err == nil && h != nil
	}}
	return func(w http.ResponseWriter, r *http.Request) {
		at := now()
		h, err := session.Load(r.Context(), pool, hw.Cookie(r, session.CookieName), at, getenv)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if h == nil {
			if onAppHost(r, getenv) {
				auth.RootLoginHandler(pool, getenv, now).ServeHTTP(w, r)
				return
			}
			public.ServeLanding(w, r, deps)
			return
		}
		var host *session.Host
		if r.Method != http.MethodGet || h.ImpersonationExpired {
			host, err = hw.Login(w, r, pool, getenv, at)
			if err != nil {
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			if host == nil {
				return
			}
		} else {
			if !h.Impersonating {
				pending, err := session.AcceptancePending(r.Context(), pool, h.Account.ID, getenv)
				if err != nil {
					http.Error(w, "Internal Server Error", http.StatusInternalServerError)
					return
				}
				if pending {
					http.Redirect(w, r, "/account/accept?next="+hw.QuotePath(r.URL.Path), http.StatusSeeOther)
					return
				}
			}
			host = h
			hw.NoteSession(r.Context(), host.Payload, getenv, at)
		}
		if host.Delegated && !host.Impersonating && !hw.DelegatedRouteAllowed(r.Method, r.URL.Path, host.RoleOrOwner()) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		r, cancelShell := layout.PreloadShell(r, layout.Env{Pool: pool, Getenv: getenv, Now: at}, host)
		defer cancelShell()
		today := stays.PragueToday(at)
		calView := r.URL.Query().Get("cal_view") != "" || strings.HasPrefix(r.URL.RawQuery, "cal_")
		lang := hw.Lang(r)
		var (
			data         DashboardData
			aptMeta      map[int64]calendar.AptActivityMeta
			dismissed    map[string]bool
			nudgeSnoozed bool
		)
		err = runBounded(r.Context(), 2,
			func(ctx context.Context) error {
				return welcomeback.Check(ctx, pool, host.Account.ID, host.Workspace.ID, today)
			},
			func(ctx context.Context) error {
				var err error
				data, aptMeta, dismissed, nudgeSnoozed, err = loadDashboardParallel(ctx, pool, getenv, host.Workspace.ID, at, calView, lang)
				return err
			},
		)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if data.FeedCount > 0 && !host.Impersonating {
			ical.TriggerOwnerBackgroundSync(pool, getenv, host.Workspace.ID, func(ctx context.Context, ownerID int64) {
				if _, err := calendar.CheckDeadlines(ctx, pool, getenv, time.Now().UTC(), &ownerID); err != nil {
					slog.Warn("bg_ical_check_deadlines_failed", "owner", ownerID, "err", err)
				}
			})
		}
		launchpad, celebration, err := loadLaunchpadAndCelebration(r.Context(), pool, host.Workspace.ID, data)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		data.NyLines, data.NyCount = calmNeedsYouLines(data.Rows, today, data.Lang, data.SetupBanner, data.filesByStay, aptMeta, dismissed, nudgeSnoozed)
		page := layout.Page{
			Title:      dashStrings.T(lang, "dashboard.title", nil),
			Nav:        "dashboard",
			BodyKind:   "detail",
			V2:         true,
			HowKey:     "dashboard",
			TurboCache: "cache",
		}
		pd := dashboardPage{
			DashboardData: data,
			Launchpad:     launchpad,
			Celebration:   celebration,
		}
		if host.WorkspaceBilling != nil {
			caps := billing.ResolveCapabilitiesAt(host.WorkspaceBilling.Plan, host.WorkspaceBilling.Status, host.WorkspaceBilling.TrialEndsAt, host.Workspace.Username, at, getenv)
			if caps.HasPMS {
				pd.HasPMS = true
				store := PGUltraTodayStore{Pool: pool}
				if ut, err := BuildUltraToday(r.Context(), store, host.Workspace.ID, len(data.TodayRows), data.NyCount, nil, lang); err == nil {
					ut.Receipt = loadReceipt24h(r.Context(), store, host.Workspace.ID, at)
					ut.ReceiptLine = BuildReceipt24hLine(ut.Receipt, lang)
					pd.UltraToday = ut
				}
			}
		}
		if calView {
			page.Nav = "calendar"
			page.Title = dashStrings.T(lang, "nav.calendar", nil)
			pd.Cal = buildCalendarView(data, r.URL.Query().Get("cal_property"), today)
		} else {
			pd.PropertyRails, pd.TotalActiveProps = buildPropertyRails(data.Apartments, data.Rows, today)
			pd.DesktopWindow, pd.DesktopRows = buildDesktopWindow(data.Rows, data.TodayRows, r.URL.Query().Get("window"), today)
		}
		if err := layout.Render(w, r, layout.Env{Pool: pool, Getenv: getenv, Now: at}, host, page, dashTemplates, "dashboard", pd); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	}
}

func onAppHost(r *http.Request, getenv func(string) string) bool {
	appHost := hostname(getenv("UBYHOST_APP_BASE_URL"))
	publicHost := hostname(getenv("UBYHOST_PUBLIC_BASE_URL"))
	reqHost := strings.ToLower(r.Host)
	if i := strings.Index(reqHost, ":"); i >= 0 {
		reqHost = reqHost[:i]
	}
	return appHost != "" && appHost != publicHost && strings.EqualFold(reqHost, appHost)
}

func hostname(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		if strings.Contains(raw, "://") {
			return ""
		}
		h := raw
		if i := strings.Index(h, "/"); i >= 0 {
			h = h[:i]
		}
		if i := strings.Index(h, ":"); i >= 0 {
			h = h[:i]
		}
		return strings.ToLower(h)
	}
	return strings.ToLower(u.Hostname())
}
