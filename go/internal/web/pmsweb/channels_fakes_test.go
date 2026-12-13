package pmsweb

import (
	"context"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"net/http"
	"net/http/httptest"
	"time"
)

type fakeStore struct {
	ws   map[int64]pms.WorkspaceRecord
	pmap map[[2]int64]pms.PropertyMapRecord
}

func (s *fakeStore) GetWorkspace(_ context.Context, ownerID int64, _ string) (pms.WorkspaceRecord, error) {
	rec, ok := s.ws[ownerID]
	if !ok {
		return pms.WorkspaceRecord{}, pms.ErrNotFound
	}
	return rec, nil
}

func (s *fakeStore) UpsertWorkspace(_ context.Context, rec pms.WorkspaceRecord) error {
	s.ws[rec.OwnerUserID] = rec
	return nil
}

func (s *fakeStore) GetPropertyMap(_ context.Context, ownerID, apartmentID int64, _ string) (pms.PropertyMapRecord, error) {
	rec, ok := s.pmap[[2]int64{ownerID, apartmentID}]
	if !ok {
		return pms.PropertyMapRecord{}, pms.ErrNotFound
	}
	return rec, nil
}

func (s *fakeStore) UpsertPropertyMap(_ context.Context, rec pms.PropertyMapRecord) error {
	s.pmap[[2]int64{rec.OwnerUserID, rec.ApartmentID}] = rec
	return nil
}

func (s *fakeStore) UpsertDefaultRatePlan(_ context.Context, _ pms.RatePlanRecord) (int64, error) {
	return 1, nil
}

type fakeProvider struct {
	pms.Provider
	groups, props, rooms, plans, tokens int
	tokenErr                            error
}

func (p *fakeProvider) CreateGroup(_ context.Context, _ string) (pms.Group, error) {
	p.groups++
	return pms.Group{ID: "g-1"}, nil
}

func (p *fakeProvider) CreateProperty(_ context.Context, prop pms.Property) (pms.Property, error) {
	p.props++
	prop.ID = "p-1"
	return prop, nil
}

func (p *fakeProvider) CreateRoomType(_ context.Context, rt pms.RoomType) (pms.RoomType, error) {
	p.rooms++
	rt.ID = "r-1"
	return rt, nil
}

func (p *fakeProvider) CreateRatePlan(_ context.Context, rp pms.RatePlan) (pms.RatePlan, error) {
	p.plans++
	rp.ID = "rp-1"
	return rp, nil
}

func (p *fakeProvider) CreateOneTimeToken(_ context.Context, _, _, _ string) (pms.IFrameSession, error) {
	p.tokens++
	if p.tokenErr != nil {
		return pms.IFrameSession{}, p.tokenErr
	}
	return pms.IFrameSession{Token: "tok&x=1 y"}, nil
}

type fakeFeed struct {
	calls  int
	failed int
	err    error
}

func (f *fakeFeed) PollUnackedFeed(_ context.Context) (int, int, error) {
	f.calls++
	if f.err != nil {
		return 0, 0, f.err
	}
	return 1, f.failed, nil
}

type fakeApt struct {
	name  string
	owner int64
}

type fakeApts map[int64]fakeApt

func (a fakeApts) ApartmentName(_ context.Context, id, owner int64) (string, bool, error) {
	apt, ok := a[id]
	if !ok || apt.owner != owner {
		return "", false, nil
	}
	return apt.name, true, nil
}

type chFixture struct {
	deps    ChannelsDeps
	store   *fakeStore
	prov    *fakeProvider
	feed    *fakeFeed
	host    *session.Host
	csrfOK  bool
	renders []channelsPageData
}

func newChFixture(plan, status string) *chFixture {
	fx := &chFixture{
		store:  &fakeStore{ws: map[int64]pms.WorkspaceRecord{}, pmap: map[[2]int64]pms.PropertyMapRecord{}},
		prov:   &fakeProvider{},
		feed:   &fakeFeed{},
		csrfOK: true,
	}
	fx.host = &session.Host{
		Workspace:        session.Account{ID: 7, Username: "owner@example.test", Role: "owner"},
		Account:          session.Account{ID: 7, Username: "owner@example.test", Role: "owner"},
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: plan, Status: status},
	}
	env := map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "CHANNEX_BASE_URL": "https://staging.channex.io"}
	fx.deps = ChannelsDeps{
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
		Apts:     fakeApts{7: {name: "Byt 1", owner: 7}, 9: {name: "Cizi", owner: 99}},
		Store:    fx.store,
		Provider: fx.prov,
		Feed:     fx.feed,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data channelsPageData) error {
			fx.renders = append(fx.renders, data)
			_, err := w.Write([]byte("rendered"))
			return err
		},
	}
	return fx
}

func chDo(h http.HandlerFunc, method, aptID string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/apartments/"+aptID+"/channels", nil)
	req.SetPathValue("id", aptID)
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}
