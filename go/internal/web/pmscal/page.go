package pmscal

import (
	"context"
	"errors"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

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
	data := calendarPageData{ApartmentID: sel.ID}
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
		Open:        win.Defaults.Availability == 1,
		PriceMajor:  win.Defaults.PriceMinor / 100,
		MinStay:     win.Defaults.MinStay,
	}
	return data, nil
}
