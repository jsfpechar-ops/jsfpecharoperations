package pmscal

import (
	"context"
	"errors"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const timelineWindowDays = 14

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

// loadTimeline fills the multi-property 14-day grid for every owned apartment. Missing
// provider mappings keep the rate plan defaults, as in page().
func (d CalendarDeps) loadTimeline(ctx context.Context, sc calScope, start time.Time, data *calendarPageData) error {
	end := start.AddDate(0, 0, timelineWindowDays-1)
	from, to := start.Format(time.DateOnly), end.Format(time.DateOnly)
	data.TimelineStart = from
	data.PrevStart = start.AddDate(0, 0, -timelineWindowDays).Format(time.DateOnly)
	data.NextStart = start.AddDate(0, 0, timelineWindowDays).Format(time.DateOnly)
	data.TodayStart = utcDay(d.now()).Format(time.DateOnly)
	data.RangeStart = start.Format("2 Jan 2006")
	data.RangeEnd = end.Format("2 Jan 2006")
	today := data.TodayStart
	seen := map[int64]bool{}
	for _, a := range sc.apts {
		if a.CategoryID != 0 && !seen[a.CategoryID] {
			seen[a.CategoryID] = true
			data.TimelineCategories = append(data.TimelineCategories, timelineCategory{ID: a.CategoryID, Title: a.CategoryTitle})
		}
	}
	for i := 0; i < timelineWindowDays; i++ {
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
	data.Timeline = BuildTimeline(sc.apts, bars, start, timelineWindowDays)
	for i := range data.Timeline {
		win, err := d.store().LoadWindow(ctx, sc.host.Workspace.ID, data.Timeline[i].ApartmentID, from, to)
		if err != nil && !errors.Is(err, pms.ErrNotFound) {
			return err
		}
		for j := 0; j < timelineWindowDays; j++ {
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

// page loads the window for one apartment. A missing provider mapping is not an error:
// the page renders with NotConnected set and the days shown from the rate plan defaults.
func (d CalendarDeps) page(ctx context.Context, sc calScope, sel Apartment, from time.Time, form *ariForm) (calendarPageData, error) {
	data := calendarPageData{ApartmentID: sel.ID, SelectedName: sel.Name}
	for _, a := range sc.apts {
		data.Apartments = append(data.Apartments, aptOption{ID: a.ID, Name: a.Name, Selected: a.ID == sel.ID})
	}
	if sel.ID == 0 {
		return data, nil
	}
	to := from.AddDate(0, 0, calendarWindowDays-1)
	win, err := d.store().LoadWindow(ctx, sc.host.Workspace.ID, sel.ID, from.Format(time.DateOnly), to.Format(time.DateOnly))
	switch {
	case errors.Is(err, pms.ErrNotFound):
		data.NotConnected = true
	case err != nil:
		return data, err
	}
	data.Synced = win.Pending == 0
	for i := 0; i < calendarWindowDays; i++ {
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
	if form != nil {
		data.Form = *form
		return data, nil
	}
	data.Form = ariForm{
		ApartmentID: sel.ID,
		From:        from.Format(time.DateOnly),
		To:          from.Format(time.DateOnly),
		Mode:        "unchanged",
		CTA:         "unchanged",
		CTD:         "unchanged",
		StopSell:    "unchanged",
	}
	return data, nil
}
