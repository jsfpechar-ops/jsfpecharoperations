package pmscal

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

const (
	calAptCookie  = "ubyhost_cal_apt"
	calViewCookie = "ubyhost_cal_view"
	calPrefMaxAge = 365 * 24 * 60 * 60
)

type calScope struct {
	host *session.Host
	apts []Apartment
}

// scope runs the login and HasARI checks, then loads the apartments the host owns.
// It writes the failure response itself and returns false.
func (d CalendarDeps) scope(w http.ResponseWriter, r *http.Request, at time.Time) (calScope, bool) {
	h, err := d.loginHost(w, r, at)
	if err != nil {
		log.Printf("calendar login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return calScope{}, false
	}
	if h == nil {
		return calScope{}, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if caps := billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv); !caps.HasARI {
		http.NotFound(w, r)
		return calScope{}, false
	}
	if !team.Can(h.RoleOrOwner(), team.PermCalendarRead) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return calScope{}, false
	}
	apts, err := d.store().Apartments(r.Context(), h.Workspace.ID)
	if err != nil {
		log.Printf("calendar apartments: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return calScope{}, false
	}
	if len(h.AllowedApartmentIDs) > 0 {
		filtered := make([]Apartment, 0, len(apts))
		for _, a := range apts {
			if h.CanAccessApartment(a.ID) {
				filtered = append(filtered, a)
			}
		}
		apts = filtered
	}
	return calScope{host: h, apts: apts}, true
}

// CalendarPageHandler handles GET /calendar. The month grid is the default view; week, year
// and the multi-property Gantt are opened with view=week, view=year and view=gantt. The
// chosen apartment and view are remembered in preference cookies so returning to /calendar
// reopens them.
func CalendarPageHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		q := r.URL.Query()
		sel, ok := deps.selectApartment(w, r, sc)
		if !ok {
			return
		}
		view := calendarView(q.Get("view"), hostweb.Cookie(r, calViewCookie))
		if q.Get("apartment_id") != "" && sel.ID != 0 {
			deps.rememberPref(w, r, calAptCookie, strconv.FormatInt(sel.ID, 10))
		}
		if q.Get("view") != "" {
			deps.rememberPref(w, r, calViewCookie, view)
		}
		data, err := deps.loadPage(r.Context(), sc, sel, calendarState(q, view, at), nil, at)
		if err != nil {
			log.Printf("calendar page: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if q.Get("saved") == "1" {
			data.Notice = "pmscal.notice.saved"
		}
		deps.respond(w, r, sc.host, data, http.StatusOK, at)
	}
}

// selectApartment returns the apartment named in the query, else the remembered one, else
// the first owned apartment. An unknown id in the query is a 404; an unknown remembered id
// falls back silently.
func (d CalendarDeps) selectApartment(w http.ResponseWriter, r *http.Request, sc calScope) (Apartment, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("apartment_id"))
	fromQuery := raw != ""
	if !fromQuery {
		raw = hostweb.Cookie(r, calAptCookie)
	}
	if raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if apt, found := ownedApartment(sc.apts, id); found {
				return apt, true
			}
		}
		if fromQuery {
			http.NotFound(w, r)
			return Apartment{}, false
		}
	}
	if len(sc.apts) > 0 {
		return sc.apts[0], true
	}
	return Apartment{}, true
}

// calendarView resolves the view from the query, then the remembered preference. Month is
// the default.
func calendarView(queryView, cookieView string) string {
	for _, v := range []string{queryView, cookieView} {
		switch v {
		case viewMonth, viewWeek, viewYear, viewGantt:
			return v
		}
	}
	return viewMonth
}

func (d CalendarDeps) rememberPref(w http.ResponseWriter, r *http.Request, name, value string) {
	if hostweb.Cookie(r, name) == value {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/calendar",
		MaxAge:   calPrefMaxAge,
		SameSite: http.SameSiteLaxMode,
		Secure:   hostweb.SecureCookies(d.getenv),
	})
}

// ARISaveHandler handles POST /calendar/ari.
func ARISaveHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if !sc.host.Impersonating && !team.Can(sc.host.RoleOrOwner(), team.PermPricingWrite) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		aptID, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("apartment_id")), 10, 64)
		apt, owned := ownedApartment(sc.apts, aptID)
		if err != nil || !owned {
			http.NotFound(w, r)
			return
		}
		if !deps.csrfOK(w, r, at) {
			return
		}
		edit, key := parseEdit(r, apt.ID)
		if key == "" {
			key = validateEdit(&edit, utcDay(at))
		}
		if key != "" {
			deps.renderError(w, r, sc, apt, edit, key, http.StatusBadRequest, at)
			return
		}
		deps.save(w, r, sc, apt, edit, at)
	}
}

func (d CalendarDeps) save(w http.ResponseWriter, r *http.Request, sc calScope, apt Apartment, edit ARIEdit, at time.Time) {
	ctx := r.Context()
	owner := sc.host.Workspace.ID
	stamp := at.UTC().Format(time.RFC3339)
	if txStore, ok := d.store().(TransactionalARIStore); ok {
		if err := txStore.ApplyARIEdit(ctx, owner, edit, stamp); err != nil {
			if errors.Is(err, pms.ErrNotFound) {
				d.renderError(w, r, sc, apt, edit, "pmscal.error.not_connected", http.StatusConflict, at)
				return
			}
			log.Printf("calendar save tx: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		target := fmt.Sprintf("/calendar?apartment_id=%d&from=%s&saved=1", apt.ID, edit.From)
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	win, err := d.store().LoadWindow(ctx, owner, apt.ID, edit.From, edit.To)
	if errors.Is(err, pms.ErrNotFound) {
		d.renderError(w, r, sc, apt, edit, "pmscal.error.not_connected", http.StatusConflict, at)
		return
	}
	if err != nil {
		log.Printf("calendar load window: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	write, err := planARI(win, edit, stamp)
	if err != nil {
		log.Printf("calendar plan: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if err := d.store().SaveARIRange(ctx, owner, write); err != nil {
		if errors.Is(err, pms.ErrNotFound) {
			d.renderError(w, r, sc, apt, edit, "pmscal.error.not_connected", http.StatusConflict, at)
			return
		}
		log.Printf("calendar save: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	target := fmt.Sprintf("/calendar?apartment_id=%d&from=%s&saved=1", apt.ID, edit.From)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (d CalendarDeps) renderError(w http.ResponseWriter, r *http.Request, sc calScope, apt Apartment, edit ARIEdit, key string, status int, at time.Time) {
	mode := "unchanged"
	if edit.Availability != nil {
		if *edit.Availability == 1 {
			mode = "open"
		} else {
			mode = "blocked"
		}
	}
	priceStr := ""
	if edit.PriceMajor != nil {
		priceStr = strconv.FormatInt(*edit.PriceMajor, 10)
	}
	minStr := ""
	if edit.MinStay != nil {
		minStr = strconv.Itoa(*edit.MinStay)
	}
	tri := func(b *bool) string {
		if b == nil {
			return "unchanged"
		}
		if *b {
			return "1"
		}
		return "0"
	}
	form := ariForm{
		ApartmentID: apt.ID,
		From:        edit.From,
		To:          edit.To,
		Mode:        mode,
		PriceMajor:  priceStr,
		MinStay:     minStr,
		CTA:         tri(edit.CTA),
		CTD:         tri(edit.CTD),
		StopSell:    tri(edit.StopSell),
		Days:        weekdayPresetName(edit.Weekdays),
	}
	q := url.Values{}
	if day, ok := parseDay(edit.From); ok {
		q.Set("from", day.Format(time.DateOnly))
		q.Set("start", day.Format(time.DateOnly))
		q.Set("month", day.Format("2006-01"))
	}
	data, err := d.loadPage(r.Context(), sc, apt, calendarState(q, calendarView("", hostweb.Cookie(r, calViewCookie)), at), &form, at)
	if err != nil {
		log.Printf("calendar error page: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	data.ErrorKey = key
	d.respond(w, r, sc.host, data, status, at)
}
