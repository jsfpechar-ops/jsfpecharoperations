package stayfees

// Pre-seal draft PDF preview: GET /stay-fees/{apartment_id}/preview.pdf.
// Renders the live unsealed period with a draft watermark ("NÁHLED – NEULOŽENÉ
// HLÁŠENÍ") so hosts can verify payer/authority details and totals before
// sealing a stay_fee_filing row. Nothing is written to the database.

import (
	"net/http"
	"strconv"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfeepdf"
)

func init() {
	pageAdd("GET /stay-fees/{apartment_id}/preview.pdf", func(d deps) http.HandlerFunc { return d.previewPDFHandler })
}

func (d deps) previewPDFHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	apartmentID, ok := pathID(w, r, "apartment_id")
	if !ok {
		return
	}
	c := d.enter(w, r)
	if c == nil {
		return
	}
	ctx := r.Context()
	today := pragueDay(c.at)
	defMonth := defaultMonth(today)
	selected := defMonth
	if m, ok := parseMonth(lastQuery(r, "month")); ok {
		selected = m
		if selected.After(monthStart(today.Year(), int(today.Month()))) {
			w.Header().Set("Location", "/stay-fees/"+apartmentID.text+"/preview.pdf?month="+monthKey(defMonth))
			w.WriteHeader(http.StatusSeeOther)
			return
		}
	}
	row, err := c.pathApartment(ctx, apartmentID)
	if err != nil {
		c.fail(err)
		return
	}
	if row == nil || !isActive(row.Rate) {
		c.noSuchApartment()
		return
	}
	ap, err := stayfee.LoadApartment(ctx, d.pool, row.ID)
	if err != nil {
		c.fail(err)
		return
	}
	keys, err := secure.LoadDataKeys(d.getenv)
	if err != nil {
		c.fail(err)
		return
	}
	dec := stayfee.FernetDecrypter(keys)
	u := c.at.UTC()
	scheduleToday := stayfee.Day(u.Year(), u.Month(), u.Day())
	cadence := stayfee.CadenceOf(ap)
	calcMonth := selected
	var rate *int
	opts := stayfeepdf.EnhancedOpts{Draft: true, Version: 1}
	if sealed, err := stayfee.Covering(ctx, d.pool, row.ID, selected); err != nil {
		c.fail(err)
		return
	} else if sealed != nil {
		prev := sealed.TotalDueCZK
		opts.Version = sealed.Version + 1
		opts.PriorTotalCZK = &prev
		cadence = sealed.Cadence
		if calcMonth, err = stayfee.PeriodAnchor(sealed.PeriodKey); err != nil {
			c.fail(err)
			return
		}
		if rate, err = stayfee.CorrectionRate(ctx, d.pool, ap, sealed, scheduleToday); err != nil {
			c.fail(err)
			return
		}
	}
	checked, err := stayfee.Check(ctx, d.pool, dec, ap, calcMonth, today,
		stayfee.Opts{LiveOnly: true, Cadence: cadence, Rate: rate, ScheduleToday: scheduleToday})
	if err != nil {
		c.fail(err)
		return
	}
	if len(checked.Issues) > 0 {
		c.back(monthPath(row.ID, selected), hostweb.Flash{}, c.flash("flash.stay_fees.report_blocked", nil))
		return
	}
	h, err := stayfee.HlaseniFor(ctx, d.pool, dec, checked.Group, today)
	if err != nil {
		c.fail(err)
		return
	}
	blob, err := (stayfeepdf.EnhancedRenderer{Opts: opts}).Render(*h)
	if err != nil {
		c.fail(err)
		return
	}
	periodPart := safeFilenamePart(checked.Key, monthKey(selected))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="nahled-hlaseni-`+periodPart+`.pdf"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(blob)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}
