package pmsweb

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestChannelsCrossTenantIs404(t *testing.T) {
	fx := newChFixture("ultra", "active")
	cases := []struct {
		name, method string
		h            http.HandlerFunc
	}{
		{"page", http.MethodGet, ChannelsPageHandler(fx.deps)},
		{"connect", http.MethodPost, ChannelsConnectHandler(fx.deps)},
		{"sync", http.MethodPost, ChannelsSyncHandler(fx.deps)},
	}
	for _, c := range cases {
		if rec := chDo(c.h, c.method, "9"); rec.Code != http.StatusNotFound {
			t.Fatalf("%s cross-tenant: got %d, want 404", c.name, rec.Code)
		}
	}
	if fx.prov.groups != 0 || fx.feed.calls != 0 {
		t.Fatalf("cross-tenant request reached provider or feed: groups=%d feed=%d", fx.prov.groups, fx.feed.calls)
	}
}

func TestChannelsNonUltraIs404(t *testing.T) {
	for _, plan := range []string{"standard", "max"} {
		fx := newChFixture(plan, "active")
		if rec := chDo(ChannelsPageHandler(fx.deps), http.MethodGet, "7"); rec.Code != http.StatusNotFound {
			t.Fatalf("plan %s: got %d, want 404", plan, rec.Code)
		}
		if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusNotFound {
			t.Fatalf("plan %s connect: got %d, want 404", plan, rec.Code)
		}
		if fx.prov.groups != 0 {
			t.Fatalf("plan %s provisioned a group", plan)
		}
	}
}

func TestChannelsCSRFRejected(t *testing.T) {
	fx := newChFixture("ultra", "active")
	fx.csrfOK = false
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusForbidden {
		t.Fatalf("connect without CSRF: got %d, want 403", rec.Code)
	}
	if rec := chDo(ChannelsSyncHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusForbidden {
		t.Fatalf("sync without CSRF: got %d, want 403", rec.Code)
	}
	if fx.prov.groups != 0 || fx.feed.calls != 0 {
		t.Fatalf("CSRF-rejected request ran: groups=%d feed=%d", fx.prov.groups, fx.feed.calls)
	}
}

func TestChannelsConnectProvisionsAndEmbedsFrame(t *testing.T) {
	fx := newChFixture("ultra", "active")
	rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7")
	if rec.Code != http.StatusOK {
		t.Fatalf("connect: got %d, want 200", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "frame-src https://challenges.cloudflare.com https://staging.channex.io"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP = %q, missing %q", csp, want)
		}
	}
	data := fx.renders[len(fx.renders)-1]
	if data.StatusKey != "channels.status.messages_pending" || data.Notice != "channels.notice.messages_pending" {
		t.Fatalf("without AppInstaller confirmation, want messages_pending, got status=%q notice=%q", data.StatusKey, data.Notice)
	}
	if strings.Contains(data.FrameURL, "tok&x") {
		t.Fatal("raw token leaked unencoded into iFrame URL")
	}
	u, err := url.Parse(data.FrameURL)
	if err != nil {
		t.Fatalf("frame URL does not parse: %v", err)
	}
	if origin := u.Scheme + "://" + u.Host; origin != "https://staging.channex.io" {
		t.Fatalf("frame origin = %q", origin)
	}
	q := u.Query()
	if q.Get("oauth_session_key") != "tok&x=1 y" || q.Get("app_mode") != "headless" ||
		q.Get("channels") != "BDC,ABB,VRB" || q.Get("property_id") != "p-1" || q.Get("group_id") != "g-1" {
		t.Fatalf("iFrame query wrong: %v", q)
	}
	if fx.prov.groups != 1 || fx.prov.props != 1 || fx.prov.rooms != 1 || fx.prov.plans != 1 {
		t.Fatalf("provisioning counts: groups=%d props=%d rooms=%d plans=%d", fx.prov.groups, fx.prov.props, fx.prov.rooms, fx.prov.plans)
	}
}

func TestChannelsConnectIsIdempotent(t *testing.T) {
	fx := newChFixture("ultra", "active")
	for i := 0; i < 2; i++ {
		if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
			t.Fatalf("connect %d: got %d", i, rec.Code)
		}
	}
	if fx.prov.groups != 1 || fx.prov.props != 1 || fx.prov.rooms != 1 || fx.prov.plans != 1 {
		t.Fatalf("re-connect re-provisioned: groups=%d props=%d rooms=%d plans=%d", fx.prov.groups, fx.prov.props, fx.prov.rooms, fx.prov.plans)
	}
	if fx.prov.tokens != 2 {
		t.Fatalf("tokens = %d, want one per connect", fx.prov.tokens)
	}
}

func TestChannelsSyncTriggersFeed(t *testing.T) {
	fx := newChFixture("ultra", "active")
	if rec := chDo(ChannelsSyncHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("sync: got %d", rec.Code)
	}
	if fx.feed.calls != 1 {
		t.Fatalf("feed calls = %d, want 1", fx.feed.calls)
	}
	if n := fx.renders[len(fx.renders)-1].Notice; n != "channels.notice.synced" {
		t.Fatalf("notice = %q", n)
	}
	fx.feed.failed = 1
	chDo(ChannelsSyncHandler(fx.deps), http.MethodPost, "7")
	if n := fx.renders[len(fx.renders)-1].Notice; n != "channels.notice.failed" {
		t.Fatalf("failed sync notice = %q", n)
	}
}

func TestChannelsForbiddenSetsReconnectAndConnectClearsIt(t *testing.T) {
	fx := newChFixture("ultra", "active")
	// Initial connect establishes active property map.
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("initial connect: got %d", rec.Code)
	}
	pm := fx.store.pmap[[2]int64{7, 7}]
	pm.Status = "active"
	pm.ChatEnabled = true
	fx.store.pmap[[2]int64{7, 7}] = pm

	// Sync returning 401/403 (pms.ErrForbidden) flips property map to error & NeedsReconnect=true.
	fx.feed.err = pms.ErrForbidden
	if rec := chDo(ChannelsSyncHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("forbidden sync: got %d", rec.Code)
	}
	last := fx.renders[len(fx.renders)-1]
	if !last.NeedsReconnect || last.StatusKey != "channels.status.reconnect" {
		t.Fatalf("after 403 sync: NeedsReconnect=%v StatusKey=%q", last.NeedsReconnect, last.StatusKey)
	}
	if fx.store.pmap[[2]int64{7, 7}].Status != "error" {
		t.Fatalf("stored status = %q, want error", fx.store.pmap[[2]int64{7, 7}].Status)
	}

	// Reconnecting moves error to verifying; only a provider probe promotes to active.
	fx.feed.err = nil
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("reconnect: got %d", rec.Code)
	}
	if fx.store.pmap[[2]int64{7, 7}].Status != "verifying" {
		t.Fatalf("status after reconnect = %q, want verifying", fx.store.pmap[[2]int64{7, 7}].Status)
	}
	last = fx.renders[len(fx.renders)-1]
	if !last.NeedsReconnect {
		t.Fatalf("verifying map must keep the reconnect banner until a provider probe succeeds")
	}

	// CreateOneTimeToken returning 401/403 also flips to error without 500.
	fx.prov.tokenErr = pms.ErrForbidden
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("connect with 403 token: got %d, want 200 with reconnect banner", rec.Code)
	}
	if fx.store.pmap[[2]int64{7, 7}].Status != "error" || !fx.renders[len(fx.renders)-1].NeedsReconnect {
		t.Fatalf("connect 403 did not mark reconnect: status=%q data=%+v", fx.store.pmap[[2]int64{7, 7}].Status, fx.renders[len(fx.renders)-1])
	}
}

func TestChannelsReconnectOfErroredMapStaysVerifying(t *testing.T) {
	fx := newChFixture("ultra", "active")
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("initial connect: got %d", rec.Code)
	}
	pm := fx.store.pmap[[2]int64{7, 7}]
	pm.Status = "error"
	pm.LastError = "provider refused credentials"
	fx.store.pmap[[2]int64{7, 7}] = pm

	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("reconnect: got %d", rec.Code)
	}
	got := fx.store.pmap[[2]int64{7, 7}]
	if got.Status != "verifying" || got.LastError != "" {
		t.Fatalf("after reconnect status=%q last_error=%q, want verifying and cleared", got.Status, got.LastError)
	}
	if got.ExternalPropertyID != pm.ExternalPropertyID || got.ExternalRatePlanID != pm.ExternalRatePlanID {
		t.Fatalf("reconnect changed provider IDs: %+v", got)
	}
	if !fx.renders[len(fx.renders)-1].NeedsReconnect {
		t.Fatal("verifying map must keep the reconnect banner until a provider probe succeeds")
	}
}

func TestChannelsReconnectTokenFailureKeepsErrorAndGen(t *testing.T) {
	fx := newChFixture("ultra", "active")
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("initial connect: got %d", rec.Code)
	}
	pm := fx.store.pmap[[2]int64{7, 7}]
	pm.Status = "error"
	pm.LastError = ""
	pm.ReconnectGen = 2
	fx.store.pmap[[2]int64{7, 7}] = pm

	fx.prov.tokenErr = pms.ErrForbidden
	chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7")
	if got := fx.store.pmap[[2]int64{7, 7}]; got.Status != "error" || got.ReconnectGen != 2 {
		t.Fatalf("token failure moved map: status=%q gen=%d, want error and gen 2", got.Status, got.ReconnectGen)
	}

	fx.prov.tokenErr = nil
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("reconnect after token success: got %d", rec.Code)
	}
	if got := fx.store.pmap[[2]int64{7, 7}]; got.Status != "verifying" || got.ReconnectGen != 3 {
		t.Fatalf("after token success status=%q gen=%d, want verifying and gen 3", got.Status, got.ReconnectGen)
	}
}

func TestChannelsPendingWithRatePlanStillProvisions(t *testing.T) {
	fx := newChFixture("ultra", "active")
	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("initial connect: got %d", rec.Code)
	}
	pm := fx.store.pmap[[2]int64{7, 7}]
	pm.Status = "pending"
	fx.store.pmap[[2]int64{7, 7}] = pm

	if rec := chDo(ChannelsConnectHandler(fx.deps), http.MethodPost, "7"); rec.Code != http.StatusOK {
		t.Fatalf("connect pending: got %d", rec.Code)
	}
	if got := fx.store.pmap[[2]int64{7, 7}].Status; got != "active" {
		t.Fatalf("pending provision status %q, want active (initial provisioning)", got)
	}
}
