package apartmententrycode

import "time"

// ValidUntilOK is true when validUntilISO is empty or today is on or before that date (UTC dates).
func ValidUntilOK(validUntilISO string, today time.Time) bool {
	if validUntilISO == "" {
		return true
	}
	until, err := time.Parse("2006-01-02", validUntilISO)
	if err != nil {
		return false
	}
	todayD := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	return !todayD.After(until)
}
