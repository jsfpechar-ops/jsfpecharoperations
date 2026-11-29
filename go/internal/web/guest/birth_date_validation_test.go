package guest

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

func TestServerRejectsInvalidBirthDates(t *testing.T) {
	today := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)

	badDates := []struct {
		name string
		raw  string
	}{
		{"invalid month and future year", "13.85.2177"},
		{"non-existent leap day", "29.02.2023"},
		{"future date", "01.01.2099"},
		{"before 1900", "01.01.1899"},
	}

	for _, tc := range badDates {
		t.Run(tc.name, func(t *testing.T) {
			row := validation.GuestRow{
				Surname:     "Novak",
				FirstName:   "Jan",
				BirthDate:   tc.raw,
				Nationality: "DEU",
				DocNumber:   "AB1234567",
				Purpose:     "10",
				ResCountry:  "DEU",
				ResCity:     "Berlin",
				ResStreet:   "Main 1",
			}
			issues := validation.ValidateGuestForm(row, &from, &to, today, map[string]string{"birth_date": tc.raw})
			found := false
			for _, iss := range issues {
				if iss.Field == "birth_date" && iss.Severity == "error" {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("birth_date %q was not rejected as error; issues = %+v", tc.raw, issues)
			}
		})
	}
}
