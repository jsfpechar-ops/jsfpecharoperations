package hostweb

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

type onboardingStats struct {
	entityCount   int64
	readyEntities int64
	manualStays   int64
	dismissed     string
}

type dashApartment struct {
	row         apartmentRow
	addrHouseNo string
	addrZip     string
	addrObec    string
}

func runBounded(ctx context.Context, limit int, fns ...func(context.Context) error) error {
	if len(fns) == 0 {
		return nil
	}
	if limit <= 0 || limit > len(fns) {
		limit = len(fns)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for _, fn := range fns {
		fn := fn
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err := fn(ctx); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func loadDashboardParallel(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, owner int64, at time.Time, calView bool, lang string) (DashboardData, map[int64]calendar.AptActivityMeta, map[string]bool, bool, error) {
	today := stays.PragueToday(at)
	out := DashboardData{
		TodayISO:  today.Format("2006-01-02"),
		TodayLong: formatDateLong(lang, today),
		Lang:      lang,
		CalView:   calView,
		Weekdays:  weekdays(lang),
	}
	env := strings.ToLower(strings.TrimSpace(getenv("UBYHOST_UBYPORT_ENV")))
	if env == "" {
		env = "mock"
	}
	out.DemoAvailable = env == "mock"

	var (
		apts          []dashApartment
		feedCount     int
		monthGuests   int
		monthNights   int
		monthReported int
		obStats       onboardingStats
		enrichedRows  []stays.Row
		filesByStay   map[int64]bool
		aptMeta       map[int64]calendar.AptActivityMeta
		dismissed     map[string]bool
		nudgeSnoozed  bool
	)

	err := runBounded(ctx, 4,
		func(ctx context.Context) error {
			bare, files, err := loadBareStays(ctx, pool, owner, today)
			if err != nil {
				return err
			}
			filesByStay = files
			enrichedRows, _, err = stays.EnrichDashboardRows(ctx, pool, getenv, bare, at)
			return err
		},
		func(ctx context.Context) error {
			var err error
			apts, feedCount, err = loadDashApartments(ctx, pool, owner)
			return err
		},
		func(ctx context.Context) error {
			var err error
			monthGuests, monthNights, monthReported, err = loadMonthSummaryStats(ctx, pool, owner, today)
			return err
		},
		func(ctx context.Context) error {
			var err error
			obStats, err = loadOnboardingStats(ctx, pool, owner)
			return err
		},
		func(ctx context.Context) error {
			var err error
			aptMeta, err = calendar.LoadAptActivityMeta(ctx, pool, &owner)
			return err
		},
		func(ctx context.Context) error {
			var err error
			dismissed, err = calendar.LoadDismissedAlertKeys(ctx, pool, &owner)
			return err
		},
		func(ctx context.Context) error {
			nudgeSnoozed = loadGuestLinkNudgeSnoozed(ctx, pool, owner, today)
			return nil
		},
	)
	if err != nil {
		return out, nil, nil, false, err
	}

	out.Apartments = make([]apartmentRow, len(apts))
	for i := range apts {
		out.Apartments[i] = apts[i].row
	}
	out.FeedCount = feedCount
	out.MonthGuests = monthGuests
	out.MonthNights = monthNights
	out.MonthReported = monthReported
	applyOnboardingState(owner, apts, feedCount, obStats, &out)

	for i := 0; i < 14; i++ {
		d := today.AddDate(0, 0, i)
		out.CalDays = append(out.CalDays, calDay{
			Weekday:  int(d.Weekday()+6) % 7,
			Day:      d.Day(),
			Month:    int(d.Month()),
			ShowDate: i == 0 || d.Day() == 1,
			Today:    i == 0,
		})
	}
	if len(out.Apartments) == 0 {
		return out, aptMeta, dismissed, nudgeSnoozed, nil
	}
	out.filesByStay = filesByStay
	out.Rows = enrichedRows
	out.DemoLoaded = anyDemoApartment(out.Apartments)
	out.CalRows = overviewCalendarRows(out.Apartments, out.Rows, today, out.Lang)
	out.TodayRows = todayRowsOf(out.Rows, today)
	out.KeyRows = keyRowsOf(out.Rows, today)
	out.NextArrival = nextArrivalOf(out.Rows, today)
	out.NyLines, out.NyCount = needsYouLines(out.Rows, today, out.Lang, out.SetupBanner, out.filesByStay)
	return out, aptMeta, dismissed, nudgeSnoozed, nil
}

func loadDashApartments(ctx context.Context, pool *pgxpool.Pool, owner int64) ([]dashApartment, int, error) {
	rows, err := pool.Query(ctx,
		`WITH owned AS (
		   SELECT id, internal_name, active,
		     COALESCE(addr_house_no, '') AS addr_house_no,
		     COALESCE(addr_zip, '') AS addr_zip,
		     COALESCE(addr_obec, '') AS addr_obec
		   FROM apartment
		   WHERE owner_user_id IS NOT DISTINCT FROM $1 AND archived_at IS NULL
		 ),
		 feed_counts AS (
		   SELECT apartment_id, COUNT(*) AS feeds
		   FROM ical_feed
		   WHERE active = 1 AND apartment_id IN (SELECT id FROM owned)
		   GROUP BY apartment_id
		 )
		 SELECT o.id, o.internal_name, o.active, COALESCE(fc.feeds, 0) AS feeds,
		   o.addr_house_no, o.addr_zip, o.addr_obec
		 FROM owned o
		 LEFT JOIN feed_counts fc ON fc.apartment_id = o.id
		 ORDER BY o.internal_name`, owner)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var apts []dashApartment
	var feedCount int
	for rows.Next() {
		var a dashApartment
		var active, feeds int64
		if err := rows.Scan(&a.row.ID, &a.row.Name, &active, &feeds, &a.addrHouseNo, &a.addrZip, &a.addrObec); err != nil {
			return nil, 0, err
		}
		a.row.Active = active != 0
		a.row.Feeds = int(feeds)
		feedCount += a.row.Feeds
		apts = append(apts, a)
	}
	return apts, feedCount, rows.Err()
}

func loadBareStays(ctx context.Context, pool *pgxpool.Pool, owner int64, today time.Time) ([]stays.Row, map[int64]bool, error) {
	stayRows, err := pool.Query(ctx,
		`SELECT r.id, r.apartment_id, r.date_from, r.date_to, r.status, COALESCE(r.source, ''),
			COALESCE(r.summary, ''), r.declared_guests, r.expected_guests_override, r.lead_reduced_guests,
			a.internal_name, COALESCE(a.permalink_token, ''), COALESCE(a.automation_mode, ''), a.submit_after_hours,
			s.slug AS permalink_slug,
			a.active,
			(COALESCE(TRIM(a.uby_idub), '') <> '' AND COALESCE(TRIM(a.uby_ws_user), '') <> ''
			 AND COALESCE(TRIM(a.uby_ws_password_enc), '') <> '') AS files_here
		 FROM reservation r
		 JOIN apartment a ON a.id = r.apartment_id
		 LEFT JOIN apartment_slug s ON s.apartment_id = a.id AND s.is_current = 1
		 WHERE r.status = 'active' AND a.active = 1 AND a.archived_at IS NULL AND r.archived_at IS NULL
		   AND a.owner_user_id IS NOT DISTINCT FROM $1 AND r.date_from <= $2
		 ORDER BY r.date_from`, owner, today.AddDate(0, 0, 30).Format("2006-01-02"))
	if err != nil {
		return nil, nil, err
	}
	defer stayRows.Close()
	var bare []stays.Row
	var filesByStay map[int64]bool
	for stayRows.Next() {
		var r stays.Row
		var active int
		var filesHere bool
		if err := stayRows.Scan(
			&r.Reservation.ID, &r.Reservation.ApartmentID, &r.Reservation.DateFrom, &r.Reservation.DateTo,
			&r.Reservation.Status, &r.Reservation.Source, &r.Reservation.Summary,
			&r.Reservation.Declared, &r.Reservation.Override, &r.Reservation.Reduced,
			&r.Reservation.InternalName, &r.Reservation.PermalinkToken, &r.Reservation.AutomationMode,
			&r.Reservation.SubmitAfterHours, &r.Reservation.PermalinkSlug, &active, &filesHere,
		); err != nil {
			return nil, nil, err
		}
		r.ApartmentActive = active != 0
		if filesByStay == nil {
			filesByStay = map[int64]bool{}
		}
		filesByStay[r.Reservation.ID] = filesHere
		bare = append(bare, r)
	}
	return bare, filesByStay, stayRows.Err()
}

func loadMonthSummaryStats(ctx context.Context, pool *pgxpool.Pool, owner int64, today time.Time) (monthGuests, monthNights, monthReported int, err error) {
	start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	rows, err := pool.Query(ctx,
		`WITH month_stays AS (
		   SELECT r.id, r.date_from, r.date_to
		   FROM reservation r
		   JOIN apartment a ON a.id = r.apartment_id
		   WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		     AND COALESCE(r.source, '') <> 'demo'
		     AND r.date_from < $3 AND r.date_to > $4
		 ),
		 guest_counts AS (
		   SELECT g.reservation_id,
		     COUNT(*) AS n,
		     COUNT(*) FILTER (WHERE g.submit_state = $2) AS sent
		   FROM guest g
		   WHERE g.reservation_id IN (SELECT id FROM month_stays)
		   GROUP BY g.reservation_id
		 )
		 SELECT ms.date_from, ms.date_to,
		   COALESCE(gc.n, 0) AS n,
		   COALESCE(gc.sent, 0) AS sent
		 FROM month_stays ms
		 LEFT JOIN guest_counts gc ON gc.reservation_id = ms.id`,
		owner, "sent", end.Format("2006-01-02"), start.Format("2006-01-02"))
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var from, to string
		var guests, sent int
		if err := rows.Scan(&from, &to, &guests, &sent); err != nil {
			return 0, 0, 0, err
		}
		monthGuests += guests
		monthReported += sent
		arrive, okA := pyDay(from)
		leave, okL := pyDay(to)
		if !okA || !okL {
			continue
		}
		lo, hi := arrive, leave
		if lo.Before(start) {
			lo = start
		}
		if hi.After(end) {
			hi = end
		}
		if days := int(hi.Sub(lo).Hours() / 24); days > 0 {
			monthNights += days
		}
	}
	return monthGuests, monthNights, monthReported, rows.Err()
}

func loadOnboardingStats(ctx context.Context, pool *pgxpool.Pool, owner int64) (onboardingStats, error) {
	var st onboardingStats
	err := pool.QueryRow(ctx,
		`WITH le AS (
		   SELECT COUNT(*) AS total,
		     COUNT(*) FILTER (WHERE TRIM(COALESCE(name, '')) <> ''
		       AND TRIM(COALESCE(seat, '')) <> '' AND TRIM(COALESCE(ico, '')) <> ''
		       AND TRIM(COALESCE(contact_email, '')) <> '') AS ready
		   FROM legal_entity
		   WHERE owner_user_id IS NOT DISTINCT FROM $1
		 )
		 SELECT
		   (SELECT total FROM le),
		   (SELECT ready FROM le),
		   (SELECT COUNT(*) FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		      WHERE a.owner_user_id IS NOT DISTINCT FROM $1 AND a.archived_at IS NULL
		        AND r.status = 'active' AND r.source = 'manual'),
		   COALESCE((SELECT value FROM settings WHERE key = $2), '0')`,
		owner, "onboarding_dismissed_"+itoa(int(owner)),
	).Scan(&st.entityCount, &st.readyEntities, &st.manualStays, &st.dismissed)
	return st, err
}

func applyOnboardingState(owner int64, apartments []dashApartment, feedCount int, obs onboardingStats, out *DashboardData) {
	apartmentCount := len(apartments)
	hasStays := feedCount > 0 || obs.manualStays > 0
	entityTotal, entityReady := int(obs.entityCount), int(obs.readyEntities)
	var firstID int64
	var addrOK bool
	if apartmentCount > 0 {
		firstID = apartments[0].row.ID
		addrOK = addressComplete(apartments[0].addrHouseNo, apartments[0].addrZip, apartments[0].addrObec)
	}
	steps := []obStep{
		{ID: "entity", Done: entityReady > 0, URL: "/entities", LearnURL: "/guide#setup"},
		{ID: "property", Done: apartmentCount > 0, URL: apartmentNewURL(entityTotal), LearnURL: "/guide#setup"},
		{ID: "calendars", Done: hasStays, URL: propertyBookingsURL(firstID), ManualURL: "/reservations#add-stay-panel", LearnURL: "/guide#stays"},
		{ID: "automation", Done: false, URL: propertyReportingURL(firstID), LearnURL: "/guide#reporting"},
		{ID: "guest_link", Done: false, URL: propertyGuestsURL(firstID), LearnURL: "/guide#guests"},
	}
	completed := 0
	for i := range steps {
		if steps[i].Done {
			completed++
		}
	}
	st := OnboardingState{
		Steps: steps, Completed: completed, Total: len(steps),
		Percent: percentOf(completed, len(steps)), FirstApartment: firstID,
	}
	if st.Total > 0 {
		st.Finished = completed == st.Total
	}
	for i := range steps {
		if !steps[i].Done {
			st.Current = &steps[i]
			break
		}
	}
	st.Dismissed = strings.TrimSpace(obs.dismissed) == "1"
	wizard := wizardStep(apartmentCount > 0, firstID, addrOK, hasStays)
	st.WizardComplete = wizard == "complete"
	st.SetupURL = setupURL(wizard, apartmentCount > 0, firstID)
	out.Onboarding = st
	out.SetupBanner = !st.WizardComplete && !st.Dismissed
	out.SetupURL = st.SetupURL
}
