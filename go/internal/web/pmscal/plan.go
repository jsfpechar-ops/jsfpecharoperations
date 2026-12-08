package pmscal

import (
	"encoding/json"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	ariKindAvail     = "availability"
	ariKindRestr     = "restrictions"
	maxRangeDays     = 365
	maxPriceMajor    = 10000000
	maxMinStayNights = 365
)

// ARIEdit is one submitted ARI form. Availability is 1 for open and 0 for blocked.
type ARIEdit struct {
	ApartmentID  int64
	From         string
	To           string
	Availability int
	PriceMajor   int64
	MinStay      int
	CTA          bool
	CTD          bool
	StopSell     bool
}

// validateEdit normalises the dates in e and returns the localized key of the
// first failing field, or "" when the edit is valid.
func validateEdit(e *ARIEdit, today time.Time) string {
	from, errF := time.Parse(time.DateOnly, e.From)
	to, errT := time.Parse(time.DateOnly, e.To)
	if errF != nil || errT != nil {
		return "pmscal.error.date"
	}
	e.From, e.To = from.Format(time.DateOnly), to.Format(time.DateOnly)
	switch {
	case from.Before(today):
		return "pmscal.error.past"
	case to.Before(from):
		return "pmscal.error.order"
	case to.Sub(from) > maxRangeDays*24*time.Hour:
		return "pmscal.error.range"
	case e.PriceMajor < 0 || e.PriceMajor > maxPriceMajor:
		return "pmscal.error.price"
	case e.MinStay < 1 || e.MinStay > maxMinStayNights:
		return "pmscal.error.min_stay"
	}
	return ""
}

// stateOf returns the stored day, or the rate plan defaults when no row exists yet.
func (w Window) stateOf(date string) DayState {
	if s, ok := w.Days[date]; ok {
		return s
	}
	return w.Defaults
}

type changes struct {
	avail, price, minStay, cta, ctd, stop bool
}

func (c *changes) note(old, next DayState) {
	c.avail = c.avail || old.Availability != next.Availability
	c.price = c.price || old.PriceMinor != next.PriceMinor
	c.minStay = c.minStay || old.MinStay != next.MinStay
	c.cta = c.cta || old.CTA != next.CTA
	c.ctd = c.ctd || old.CTD != next.CTD
	c.stop = c.stop || old.StopSell != next.StopSell
}

func (c changes) restrictions() bool {
	return c.price || c.minStay || c.cta || c.ctd || c.stop
}

// planARI turns one validated edit into the stored state and the outbox rows it needs.
// Availability and restrictions go to separate rows. A restriction row carries a
// pointer only for the fields that changed, so a partial update never clobbers the rest.
func planARI(win Window, e ARIEdit, stamp string) (ARIWrite, error) {
	from, err := time.Parse(time.DateOnly, e.From)
	if err != nil {
		return ARIWrite{}, err
	}
	to, err := time.Parse(time.DateOnly, e.To)
	if err != nil {
		return ARIWrite{}, err
	}
	next := DayState{
		Availability: e.Availability,
		PriceMinor:   e.PriceMajor * 100,
		MinStay:      e.MinStay,
		CTA:          e.CTA,
		CTD:          e.CTD,
		StopSell:     e.StopSell,
	}
	write := ARIWrite{ApartmentID: e.ApartmentID, RatePlanID: win.RatePlanID, Day: next, UpdatedAt: stamp}
	var chg changes
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		write.Dates = append(write.Dates, key)
		chg.note(win.stateOf(key), next)
	}
	if chg.avail {
		row, err := outboxRow(ariKindAvail, []pms.AvailabilityUpdate{{
			PropertyID:   win.Map.PropertyID,
			RoomTypeID:   win.Map.RoomTypeID,
			DateFrom:     e.From,
			DateTo:       e.To,
			Availability: e.Availability,
		}})
		if err != nil {
			return ARIWrite{}, err
		}
		write.Outbox = append(write.Outbox, row)
	}
	if chg.restrictions() {
		upd := pms.RestrictionUpdate{
			PropertyID: win.Map.PropertyID,
			RatePlanID: win.Map.RatePlanID,
			DateFrom:   e.From,
			DateTo:     e.To,
		}
		if chg.price {
			upd.Rate = &next.PriceMinor
		}
		if chg.minStay {
			upd.MinStayArrival = &next.MinStay
		}
		if chg.cta {
			upd.ClosedToArrival = &next.CTA
		}
		if chg.ctd {
			upd.ClosedToDeparture = &next.CTD
		}
		if chg.stop {
			upd.StopSell = &next.StopSell
		}
		row, err := outboxRow(ariKindRestr, []pms.RestrictionUpdate{upd})
		if err != nil {
			return ARIWrite{}, err
		}
		write.Outbox = append(write.Outbox, row)
	}
	return write, nil
}

func outboxRow(kind string, payload any) (OutboxRow, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return OutboxRow{}, err
	}
	return OutboxRow{Kind: kind, Payload: string(raw)}, nil
}
