package pmscal

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	ganttWindowShort = 14
	ganttWindowLong  = 30
	ganttWindowYear  = 365
)

// ganttDays returns the Gantt window length. Any whole number of days from 1 to 365 is
// accepted; a missing or non-numeric value falls back to 14.
func ganttDays(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return ganttWindowShort
	}
	return min(max(n, 1), ganttWindowYear)
}

type timelineDay struct {
	Date       string
	WeekdayKey string
	DayNum     string
	IsWeekend  bool
	IsToday    bool
}

type timelineCategory struct {
	ID    int64
	Title string
}

var weekdayKeys = [7]string{"pmscal.weekday.0", "pmscal.weekday.1", "pmscal.weekday.2", "pmscal.weekday.3", "pmscal.weekday.4", "pmscal.weekday.5", "pmscal.weekday.6"}

// loadTimeline fills the multi-property day grid for every owned apartment. Missing
// provider mappings keep the rate plan defaults, as in page().
func (d CalendarDeps) loadTimeline(ctx context.Context, sc calScope, start time.Time, days int, data *calendarPageData) error {
	end := start.AddDate(0, 0, days-1)
	from, to := start.Format(time.DateOnly), end.Format(time.DateOnly)
	data.GanttDays = days
	data.TimelineStart = from
	data.PrevStart = start.AddDate(0, 0, -days).Format(time.DateOnly)
	data.NextStart = start.AddDate(0, 0, days).Format(time.DateOnly)
	data.TodayStart = utcDay(d.now()).Format(time.DateOnly)
	data.RangeStart = start.Format("02.01.2006")
	data.RangeEnd = end.Format("02.01.2006")
	today := data.TodayStart
	seen := map[int64]bool{}
	for _, a := range sc.apts {
		if a.CategoryID != 0 && !seen[a.CategoryID] {
			seen[a.CategoryID] = true
			data.TimelineCategories = append(data.TimelineCategories, timelineCategory{ID: a.CategoryID, Title: a.CategoryTitle})
		}
	}
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i)
		wd := day.Weekday()
		data.TimelineDays = append(data.TimelineDays, timelineDay{
			Date:       day.Format(time.DateOnly),
			WeekdayKey: weekdayKeys[wd],
			DayNum:     day.Format("2"),
			IsWeekend:  wd == time.Saturday || wd == time.Sunday,
			IsToday:    day.Format(time.DateOnly) == today,
		})
	}
	ts, ok := d.store().(TimelineStore)
	if !ok {
		return nil
	}
	bars, err := ts.LoadTimelineBars(ctx, sc.host.Workspace.ID, from, to)
	if err != nil {
		return err
	}
	data.Timeline = BuildTimeline(sc.apts, bars, start, days)
	for i := range data.Timeline {
		win, err := d.store().LoadWindow(ctx, sc.host.Workspace.ID, data.Timeline[i].ApartmentID, from, to)
		if err != nil && !errors.Is(err, pms.ErrNotFound) {
			return err
		}
		for j := 0; j < days; j++ {
			key := start.AddDate(0, 0, j).Format(time.DateOnly)
			data.Timeline[i].Prices = append(data.Timeline[i].Prices, win.stateOf(key).PriceMinor/100)
		}
	}
	data.Groups = GroupTimeline(data.Timeline)
	return nil
}

func ownedApartment(apts []Apartment, id int64) (Apartment, bool) {
	for _, a := range apts {
		if a.ID == id {
			return a, true
		}
	}
	return Apartment{}, false
}

// page loads the nightly window for one apartment over days days from `from`. A missing
// provider mapping is not an error: the page renders with NotConnected set and the days
// shown from the rate plan defaults. A nil form leaves the drawer for the caller to fill.
func (d CalendarDeps) page(ctx context.Context, sc calScope, sel Apartment, from time.Time, days int, form *ariForm) (calendarPageData, error) {
	data := calendarPageData{ApartmentID: sel.ID, SelectedName: sel.Name}
	for _, a := range sc.apts {
		data.Apartments = append(data.Apartments, aptOption{ID: a.ID, Name: a.Name, Selected: a.ID == sel.ID})
	}
	if form != nil {
		data.Form = *form
	}
	if sel.ID == 0 {
		return data, nil
	}
	to := from.AddDate(0, 0, days-1)
	win, err := d.store().LoadWindow(ctx, sc.host.Workspace.ID, sel.ID, from.Format(time.DateOnly), to.Format(time.DateOnly))
	switch {
	case errors.Is(err, pms.ErrNotFound):
		data.NotConnected = true
	case err != nil:
		return data, err
	}
	data.Synced = win.Pending == 0
	for i := 0; i < days; i++ {
		day := from.AddDate(0, 0, i)
		key := day.Format(time.DateOnly)
		s := win.stateOf(key)
		data.Days = append(data.Days, dayCell{
			Date:       key,
			Label:      day.Format("2"),
			PriceMajor: s.PriceMinor / 100,
			MinStay:    s.MinStay,
			Blocked:    s.Availability == 0,
		})
	}
	return data, nil
}

// calState is the view a calendar request renders: the month, week or year calendar, or
// the multi-property Gantt.
type calState struct {
	view  string
	first time.Time
	start time.Time
	year  int
	days  int
	focus time.Time
}

// calendarState reads the view parameters. The focus day is the drawer's default range.
// The day parameter carries the focus across view switches without opening the drawer.
func calendarState(q url.Values, view string, at time.Time) calState {
	focus, hasFocus := parseDay(q.Get("from"))
	if !hasFocus {
		focus, hasFocus = parseDay(q.Get("day"))
	}
	st := calState{view: view}
	switch view {
	case viewGantt:
		st.days = ganttDays(q.Get("days"))
		st.start = windowStart(q.Get("start"), at)
		st.focus = st.start
	case viewWeek:
		st.start = weekStart(q.Get("start"), focus, hasFocus, at)
		st.focus = defaultWeekFocus(st.start, at)
	case viewYear:
		st.year = yearOf(q.Get("year"), focus, hasFocus, at)
		st.focus = defaultYearFocus(st.year, at)
	default:
		st.first = monthStart(q.Get("month"), focus, hasFocus, at)
		st.focus = defaultMonthFocus(st.first, at)
	}
	if hasFocus {
		st.focus = focus
	}
	return st
}

// loadPage renders the requested view for one apartment.
func (d CalendarDeps) loadPage(ctx context.Context, sc calScope, sel Apartment, st calState, form *ariForm, at time.Time) (calendarPageData, error) {
	var data calendarPageData
	var err error
	switch st.view {
	case viewGantt:
		data, err = d.page(ctx, sc, sel, st.start, st.days, form)
		if err == nil {
			err = d.loadTimeline(ctx, sc, st.start, st.days, &data)
		}
	case viewWeek:
		data, err = d.page(ctx, sc, sel, st.start, 7, form)
		if err == nil {
			err = d.loadWeek(ctx, sc, sel, st.start, at, &data)
		}
	case viewYear:
		jan := time.Date(st.year, time.January, 1, 0, 0, 0, 0, time.UTC)
		data, err = d.page(ctx, sc, sel, jan, daysInYear(st.year), form)
		if err == nil {
			err = d.loadYear(ctx, sc, sel, st.year, at, &data)
		}
	default:
		gridStart, gridEnd := monthBounds(st.first)
		days := int(gridEnd.Sub(gridStart)/(24*time.Hour)) + 1
		data, err = d.page(ctx, sc, sel, gridStart, days, form)
		if err == nil {
			err = d.loadMonth(ctx, sc, sel, st.first, gridStart, gridEnd, at, &data)
		}
	}
	if err != nil {
		return data, err
	}
	data.View = st.view
	if form == nil {
		data.Form = defaultForm(sel.ID, st.focus)
	}
	return data, nil
}

func defaultForm(aptID int64, focus time.Time) ariForm {
	day := focus.Format(time.DateOnly)
	return ariForm{
		ApartmentID: aptID,
		From:        day,
		To:          day,
		Mode:        "unchanged",
		CTA:         "unchanged",
		CTD:         "unchanged",
		StopSell:    "unchanged",
		Days:        "all",
	}
}

func parseDay(raw string) (time.Time, bool) {
	d, err := time.Parse(time.DateOnly, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return d, true
}
