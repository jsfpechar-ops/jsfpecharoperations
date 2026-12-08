package pmscal

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func parseEdit(r *http.Request, aptID int64) (ARIEdit, string) {
	e := ARIEdit{ApartmentID: aptID, From: r.PostForm.Get("date_from"), To: r.PostForm.Get("date_to")}
	switch r.PostForm.Get("availability_mode") {
	case "open":
		e.Availability = 1
	case "blocked":
		e.Availability = 0
	default:
		return e, "pmscal.error.mode"
	}
	price, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("price_major")), 10, 64)
	if err != nil {
		return e, "pmscal.error.price"
	}
	minStay, err := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("min_stay")))
	if err != nil {
		return e, "pmscal.error.min_stay"
	}
	e.PriceMajor, e.MinStay = price, minStay
	e.CTA = checked(r, "cta")
	e.CTD = checked(r, "ctd")
	e.StopSell = checked(r, "stop_sell")
	return e, ""
}

func checked(r *http.Request, name string) bool {
	switch r.PostForm.Get(name) {
	case "1", "on", "true":
		return true
	}
	return false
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
