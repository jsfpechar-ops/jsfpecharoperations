package apartmententrycode

import "time"

// pragueDay is the calendar date of t in Europe/Prague (guest stay windows use Prague).
func pragueDay(t time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		loc = time.UTC
	}
	x := t.In(loc)
	return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, loc)
}

// ValidUntilOK is true when validUntilISO is empty or today (Prague) is on or before that date.
func ValidUntilOK(validUntilISO string, today time.Time) bool {
	if validUntilISO == "" {
		return true
	}
	until, err := time.Parse("2006-01-02", validUntilISO)
	if err != nil {
		return false
	}
	untilD := time.Date(until.Year(), until.Month(), until.Day(), 0, 0, 0, 0, time.UTC)
	todayP := pragueDay(today)
	todayDate := time.Date(todayP.Year(), todayP.Month(), todayP.Day(), 0, 0, 0, 0, time.UTC)
	return !todayDate.After(untilD)
}
