package reviews

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type rvFixture struct {
	deps    Deps
	store   *fakeStore
	prov    *fakeProvider
	drafter *fakeDrafter
	raise   *fakeRaise
	host    *session.Host
	csrfOK  bool
	renders []pageData
}

func newRvFixture(plan string) *rvFixture {
	fx := &rvFixture{store: newFakeStore(), drafter: &fakeDrafter{}, raise: &fakeRaise{}, csrfOK: true}
	fx.prov = &fakeProvider{store: fx.store}
	fx.host = &session.Host{
		Workspace:        session.Account{ID: 7, Username: "owner@example.test", Role: "owner"},
		Account:          session.Account{ID: 7, Username: "owner@example.test", Role: "owner"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: plan, Status: "active"},
	}
	env := map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}
	fx.deps = Deps{
		Getenv: func(k string) string { return env[k] },
		Now:    func() time.Time { return time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC) },
		Login:  func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) { return fx.host, nil },
		CSRF: func(w http.ResponseWriter, _ *http.Request, _ time.Time) bool {
			if fx.csrfOK {
				return true
			}
			http.Error(w, "csrf", http.StatusForbidden)
			return false
		},
		Store:    fx.store,
		Provider: fx.prov,
		Drafter:  fx.drafter,
		Raise:    fx.raise.raise,
		Render: func(_ http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
			fx.renders = append(fx.renders, data)
			return nil
		},
	}
	return fx
}

func rvDo(h http.HandlerFunc, method, path, id string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}
