package pmscal

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func parseEdit(r *http.Request, aptID int64) (ARIEdit, string) {
	e := ARIEdit{ApartmentID: aptID, From: r.PostForm.Get("date_from"), To: r.PostForm.Get("date_to")}
	switch strings.TrimSpace(r.PostForm.Get("availability_mode")) {
	case "", "unchanged":
		// Leave existing day availability untouched (never reopen blocked nights on price-only edits).
	case "open":
		v := 1
		e.Availability = &v
	case "blocked":
		v := 0
		e.Availability = &v
	default:
		return e, "pmscal.error.mode"
	}

	if rawPrice := strings.TrimSpace(r.PostForm.Get("price_major")); rawPrice != "" {
		price, err := strconv.ParseInt(rawPrice, 10, 64)
		if err != nil {
			return e, "pmscal.error.price"
		}
		e.PriceMajor = &price
	}
	if rawMin := strings.TrimSpace(r.PostForm.Get("min_stay")); rawMin != "" {
		minStay, err := strconv.Atoi(rawMin)
		if err != nil {
			return e, "pmscal.error.min_stay"
		}
		e.MinStay = &minStay
	}
	e.CTA = parseTriBool(r.PostForm.Get("cta"))
	e.CTD = parseTriBool(r.PostForm.Get("ctd"))
	e.StopSell = parseTriBool(r.PostForm.Get("stop_sell"))
	return e, ""
}

func parseTriBool(raw string) *bool {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "1", "on", "true":
		v := true
		return &v
	case "0", "off", "false":
		v := false
		return &v
	default:
		return nil
	}
}

func utcDay(at time.Time) time.Time {
	u := at.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// windowStart returns the first day of the calendar window: the requested day when it
// parses, otherwise today in UTC.
func windowStart(raw string, at time.Time) time.Time {
	if d, err := time.Parse(time.DateOnly, strings.TrimSpace(raw)); err == nil {
		return d
	}
	return utcDay(at)
}
