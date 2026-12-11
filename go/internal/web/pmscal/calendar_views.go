package pmscal

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// yearDay is one cell of a year-view mini month. HasStays marks a night covered by a stay.
type yearDay struct {
	Date     string
	DayNum   string
	IsOther  bool
	IsToday  bool
	HasStays bool
}

// yearMonth is one mini month of the year view, Monday-first.
type yearMonth struct {
	TitleKey string
	Month    string
	Weeks    [][]yearDay
}

// mondayOf returns the Monday on or before day.
func mondayOf(day time.Time) time.Time {
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// weekStart returns the Monday of the requested week: the start parameter when it parses,
// else the focus day, else today.
func weekStart(rawStart string, focus time.Time, hasFocus bool, at time.Time) time.Time {
	day := utcDay(at)
	if d, err := time.Parse(time.DateOnly, strings.TrimSpace(rawStart)); err == nil {
		day = d
	} else if hasFocus {
		day = focus
	}
	return mondayOf(day)
}

// defaultWeekFocus is today when the shown week contains it, otherwise the week's Monday.
func defaultWeekFocus(start time.Time, at time.Time) time.Time {
	today := utcDay(at)
	if !today.Before(start) && today.Before(start.AddDate(0, 0, 7)) {
		return today
	}
	return start
}

// yearOf returns the requested year, else the year of the focus day, else this year.
func yearOf(rawYear string, focus time.Time, hasFocus bool, at time.Time) int {
	if y, err := strconv.Atoi(strings.TrimSpace(rawYear)); err == nil && y >= 1900 && y <= 2100 {
		return y
	}
	if hasFocus {
		return focus.Year()
	}
	return utcDay(at).Year()
}

// defaultYearFocus is today when the shown year contains it, otherwise 1 January.
func defaultYearFocus(year int, at time.Time) time.Time {
	today := utcDay(at)
	if today.Year() == year {
		return today
	}
	return time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
}

// daysInYear counts the days from 1 January to 31 December, leap years included.
func daysInYear(year int) int {
	jan := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	return int(jan.AddDate(1, 0, 0).Sub(jan) / (24 * time.Hour))
}

// loadWeek fills the single-week calendar for the apartment. The page's day prices come
// from the rate window already loaded by the caller.
func (d CalendarDeps) loadWeek(ctx context.Context, sc calScope, sel Apartment, start time.Time, at time.Time, data *calendarPageData) error {
	end := start.AddDate(0, 0, 6)
	today := utcDay(at)
	data.RangeStart = start.Format("02.01.2006")
	data.RangeEnd = end.Format("02.01.2006")
	data.WeekStart = start.Format(time.DateOnly)
	data.WeekPrev = start.AddDate(0, 0, -7).Format(time.DateOnly)
	data.WeekNext = start.AddDate(0, 0, 7).Format(time.DateOnly)
	data.WeekToday = mondayOf(today).Format(time.DateOnly)
	data.MonthWeekdayKeys = monthWeekdayKeys()

	bars, err := d.aptBars(ctx, sc, sel, start, end)
	if err != nil {
		return err
	}
	cells := buildMonthCells(data.Days, bars, 0, today.Format(time.DateOnly))
	data.CalWeeks = chunkWeeks(cells)
	return nil
}

// loadYear fills the twelve mini months of one year and marks the nights that have a stay.
func (d CalendarDeps) loadYear(ctx context.Context, sc calScope, sel Apartment, year int, at time.Time, data *calendarPageData) error {
	jan := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	dec := time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
	today := utcDay(at)
	bars, err := d.aptBars(ctx, sc, sel, jan, dec)
	if err != nil {
		return err
	}
	busy := map[string]bool{}
	for _, b := range bars {
		from, errFrom := time.Parse(time.DateOnly, b.DateFrom)
		to, errTo := time.Parse(time.DateOnly, b.DateTo)
		if errFrom != nil || errTo != nil {
			continue
		}
		for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
			busy[day.Format(time.DateOnly)] = true
		}
	}
	data.Year = year
	data.YearPrev = year - 1
	data.YearNext = year + 1
	data.YearToday = today.Year()
	data.YearMonths = make([]yearMonth, 0, 12)
	for m := time.January; m <= time.December; m++ {
		first := time.Date(year, m, 1, 0, 0, 0, 0, time.UTC)
		gridStart, gridEnd := monthBounds(first)
		var days []yearDay
		for day := gridStart; !day.After(gridEnd); day = day.AddDate(0, 0, 1) {
			key := day.Format(time.DateOnly)
			days = append(days, yearDay{
				Date:     key,
				DayNum:   day.Format("2"),
				IsOther:  day.Month() != m,
				IsToday:  key == today.Format(time.DateOnly),
				HasStays: busy[key],
			})
		}
		data.YearMonths = append(data.YearMonths, yearMonth{
			TitleKey: monthNameKey(m),
			Month:    first.Format("2006-01"),
			Weeks:    chunkWeeks(days),
		})
	}
	data.MonthWeekdayKeys = monthWeekdayKeys()
	return nil
}
