package pmscal

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

const calendarWindowDays = 31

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

// CalendarPageHandler handles GET /calendar.
func CalendarPageHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		var sel Apartment
		if raw := strings.TrimSpace(r.URL.Query().Get("apartment_id")); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			found := false
			if sel, found = ownedApartment(sc.apts, id); !found {
				http.NotFound(w, r)
				return
			}
		} else if len(sc.apts) > 0 {
			sel = sc.apts[0]
		}
		data, err := deps.page(r.Context(), sc, sel, windowStart(r.URL.Query().Get("from"), at), nil)
		if err != nil {
			log.Printf("calendar window: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if err := deps.loadTimeline(r.Context(), sc, windowStart(r.URL.Query().Get("start"), at), &data); err != nil {
			log.Printf("calendar timeline: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if r.URL.Query().Get("saved") == "1" {
			data.Notice = "pmscal.notice.saved"
		}
		deps.respond(w, r, sc.host, data, http.StatusOK, at)
	}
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
	}
	data, err := d.page(r.Context(), sc, apt, windowStart(edit.From, at), &form)
	if err != nil {
		log.Printf("calendar error page: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	data.ErrorKey = key
	d.respond(w, r, sc.host, data, status, at)
}
