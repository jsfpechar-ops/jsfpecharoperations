package pmscal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

var fixedNow = time.Date(2026, 12, 8, 19, 25, 0, 0, time.UTC)

type fakeStore struct {
	apts    []Apartment
	win     Window
	winErr  error
	saved   []ARIWrite
	saveErr error
}

func (f *fakeStore) Apartments(context.Context, int64) ([]Apartment, error) {
	return f.apts, nil
}

func (f *fakeStore) LoadWindow(context.Context, int64, int64, string, string) (Window, error) {
	return f.win, f.winErr
}

func (f *fakeStore) SaveARIRange(_ context.Context, _ int64, w ARIWrite) error {
	f.saved = append(f.saved, w)
	return f.saveErr
}

type renderSpy struct {
	data   calendarPageData
	status int
	calls  int
}

func fakeLogin(plan string) LoginFunc {
	return func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) {
		acct := session.Account{ID: 7, Username: "host@example.test"}
		return &session.Host{
			Account:          acct,
			Workspace:        acct,
			WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: plan, Status: "active"},
		}, nil
	}
}

func fakeCSRF(ok bool) CSRFCheck {
	return func(w http.ResponseWriter, _ *http.Request, _ time.Time) bool {
		if !ok {
			http.Error(w, "forbidden", http.StatusForbidden)
		}
		return ok
	}
}

func ultraEnv(key string) string {
	if key == "UBYHOST_PMS_ENABLED" || key == "UBYHOST_ULTRA_ENABLED" {
		return "1"
	}
	return ""
}

func newTestDeps(plan string, st *fakeStore, csrfOK bool) (CalendarDeps, *renderSpy) {
	spy := &renderSpy{}
	deps := CalendarDeps{
		Getenv: ultraEnv,
		Now:    func() time.Time { return fixedNow },
		Login:  fakeLogin(plan),
		CSRF:   fakeCSRF(csrfOK),
		Store:  st,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data calendarPageData, status int) error {
			spy.data, spy.status = data, status
			spy.calls++
			w.WriteHeader(status)
			return nil
		},
	}
	return deps, spy
}

func connectedStore() *fakeStore {
	return &fakeStore{
		apts: []Apartment{{ID: 1, Name: "Vinohrady"}},
		win: Window{
			RatePlanID: 5,
			Defaults:   DayState{Availability: 1, PriceMinor: 240000, MinStay: 2},
			Days:       map[string]DayState{},
			Map:        Mapping{PropertyID: "prop-1", RoomTypeID: "rt-1", RatePlanID: "rp-1"},
		},
	}
}

func validForm(from, to string) url.Values {
	return url.Values{
		"date_from":         {from},
		"date_to":           {to},
		"availability_mode": {"open"},
		"price_major":       {"2400"},
		"min_stay":          {"2"},
	}
}

func postARI(deps CalendarDeps, aptID string, form url.Values) *httptest.ResponseRecorder {
	form.Set("apartment_id", aptID)
	req := httptest.NewRequest(http.MethodPost, "/calendar/ari", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	ARISaveHandler(deps).ServeHTTP(rec, req)
	return rec
}

func getCalendar(deps CalendarDeps, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/calendar?"+query, nil)
	rec := httptest.NewRecorder()
	CalendarPageHandler(deps).ServeHTTP(rec, req)
	return rec
}
