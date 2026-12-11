package pmscal

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	viewMonth = "month"
	viewWeek  = "week"
	viewYear  = "year"
	viewGantt = "gantt"

	monthMaxStays = 3
)

// monthStay is one stay drawn as a pill on a calendar cell. Only the first cell of a stay,
// and the first cell of each week row, shows the guest label; the rest show the bar. The
// continue flags square off the pill edges so consecutive nights read as one bar.
type monthStay struct {
	ReservationID  int64
	Channel        string
	ChannelClass   string
	ColorKey       string
	Label          string
	ShowLabel      bool
	ContinuesStart bool
	ContinuesEnd   bool
}

type monthCell struct {
	Date       string
	DayNum     string
	IsWeekend  bool
	IsToday    bool
	IsOther    bool
	Blocked    bool
	PriceMajor int64
	MinStay    int
	Stays      []monthStay
	More       int
}

// monthBounds returns the Monday on or before the first day of the month and the Sunday on
// or after its last day, so the grid always shows whole Mon-Sun weeks.
func monthBounds(first time.Time) (time.Time, time.Time) {
	lead := (int(first.Weekday()) + 6) % 7
	last := first.AddDate(0, 1, -1)
	trail := (7 - int(last.Weekday())) % 7
	return first.AddDate(0, 0, -lead), last.AddDate(0, 0, trail)
}

// monthStart returns the first day of the month to show: the requested month, else the
// month of the focus day, else the current month.
func monthStart(rawMonth string, focus time.Time, hasFocus bool, at time.Time) time.Time {
	if m, err := time.Parse("2006-01", strings.TrimSpace(rawMonth)); err == nil {
		return m
	}
	if hasFocus {
		return time.Date(focus.Year(), focus.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	today := utcDay(at)
	return time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// defaultMonthFocus is today when the shown month contains it, otherwise the first day.
func defaultMonthFocus(first time.Time, at time.Time) time.Time {
	today := utcDay(at)
	if today.Year() == first.Year() && today.Month() == first.Month() {
		return today
	}
	return first
}

func monthNameKey(m time.Month) string {
	return fmt.Sprintf("pmscal.month.name.%d", int(m))
}

// monthWeekdayKeys lists the weekday headers in Monday-first order.
func monthWeekdayKeys() []string {
	return []string{weekdayKeys[1], weekdayKeys[2], weekdayKeys[3], weekdayKeys[4], weekdayKeys[5], weekdayKeys[6], weekdayKeys[0]}
}

// buildMonthCells places the nightly rows and the stays that cover each night on the grid.
// bars must already be limited to the apartment shown. A zero month disables the
// outside-month shading, which the single-week view needs.
func buildMonthCells(days []dayCell, bars []TimelineBar, month time.Month, today string) []monthCell {
	cells := make([]monthCell, 0, len(days))
	for _, d := range days {
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			continue
		}
		next := day.AddDate(0, 0, 1).Format(time.DateOnly)
		c := monthCell{
			Date:       d.Date,
			DayNum:     d.Label,
			IsWeekend:  day.Weekday() == time.Saturday || day.Weekday() == time.Sunday,
			IsToday:    d.Date == today,
			IsOther:    month != 0 && day.Month() != month,
			Blocked:    d.Blocked,
			PriceMajor: d.PriceMajor,
			MinStay:    d.MinStay,
		}
		for _, b := range bars {
			if b.DateFrom > d.Date || b.DateTo <= d.Date {
				continue
			}
			if len(c.Stays) == monthMaxStays {
				c.More++
				continue
			}
			label := b.Summary
			if label == "" {
				label = b.Channel
			}
			c.Stays = append(c.Stays, monthStay{
				ReservationID:  b.ReservationID,
				Channel:        b.Channel,
				ChannelClass:   channelClass(b.Channel),
				ColorKey:       channelColorKey(b.Channel),
				Label:          label,
				ShowLabel:      b.DateFrom == d.Date || day.Weekday() == time.Monday,
				ContinuesStart: b.DateFrom != d.Date,
				ContinuesEnd:   next < b.DateTo,
			})
		}
		cells = append(cells, c)
	}
	return cells
}

// channelColorKey maps a stay's channel to a data-cal-color token from the production
// calendar palette, so the pills read the same as the rest of the host calendar.
func channelColorKey(channel string) string {
	switch channelClass(channel) {
	case "is-airbnb":
		return "pink"
	case "is-booking":
		return "blue"
	case "is-expedia":
		return "indigo"
	case "is-direct":
		return "green"
	default:
		return "ink"
	}
}

// chunkWeeks splits a run of days into Monday-first weeks of seven.
func chunkWeeks[T any](items []T) [][]T {
	weeks := make([][]T, 0, len(items)/7+1)
	for i := 0; i < len(items); i += 7 {
		weeks = append(weeks, items[i:min(i+7, len(items))])
	}
	return weeks
}

// aptBars returns the stays of one apartment that overlap the inclusive day range. The
// owner-wide timeline query is filtered here; without a timeline store there are no stays.
func (d CalendarDeps) aptBars(ctx context.Context, sc calScope, sel Apartment, from, to time.Time) ([]TimelineBar, error) {
	ts, ok := d.store().(TimelineStore)
	if !ok {
		return nil, nil
	}
	all, err := ts.LoadTimelineBars(ctx, sc.host.Workspace.ID, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	var bars []TimelineBar
	for _, b := range all {
		if b.ApartmentID == sel.ID {
			bars = append(bars, b)
		}
	}
	return bars, nil
}

// loadMonth fills the month grid for the apartment. Stays come from the owner-wide timeline
// query and are kept only when they belong to sel.
func (d CalendarDeps) loadMonth(ctx context.Context, sc calScope, sel Apartment, first, gridStart, gridEnd time.Time, at time.Time, data *calendarPageData) error {
	today := utcDay(at)
	data.MonthParam = first.Format("2006-01")
	data.MonthPrev = first.AddDate(0, -1, 0).Format("2006-01")
	data.MonthNext = first.AddDate(0, 1, 0).Format("2006-01")
	data.MonthToday = today.Format("2006-01")
	data.MonthTitleKey = monthNameKey(first.Month())
	data.MonthYear = first.Year()
	data.MonthWeekdayKeys = monthWeekdayKeys()

	bars, err := d.aptBars(ctx, sc, sel, gridStart, gridEnd)
	if err != nil {
		return err
	}
	data.MonthCells = buildMonthCells(data.Days, bars, first.Month(), today.Format(time.DateOnly))
	data.CalWeeks = chunkWeeks(data.MonthCells)
	return nil
}
