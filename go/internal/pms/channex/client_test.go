package channex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

const (
	testKey = "synthetic-api-key-0123456789"
	groupOK = `{"data":{"id":"g-1","type":"group","attributes":{}}}`
)

var bg = context.Background()

type captured struct {
	method, uri, body, key string
}

func expect(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

// newTestClient serves h and records backoff sleeps instead of waiting.
func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	var sleeps []time.Duration
	c := &Client{
		BaseURL:    srv.URL,
		APIKey:     testKey,
		HTTPClient: srv.Client(),
		MaxRetries: 3,
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	}
	return c, &sleeps
}

// recordingClient sends each request's method, URI, body and API key to the returned channel.
func recordingClient(t *testing.T, status int, respBody string) (*Client, chan captured) {
	t.Helper()
	ch := make(chan captured, 8)
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ch <- captured{method: r.Method, uri: r.URL.RequestURI(), body: string(b), key: r.Header.Get("user-api-key")}
		writeJSON(w, status, respBody)
	})
	return c, ch
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func TestAuthHeadersAndCreateGroupBody(t *testing.T) {
	c, ch := recordingClient(t, http.StatusCreated, groupOK)
	g, err := c.CreateGroup(bg, "Synthetic Group")
	expect(t, err == nil && g.ID == "g-1" && g.Title == "Synthetic Group", "group %+v err %v", g, err)
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/groups", "request %s %s", got.method, got.uri)
	expect(t, got.key == testKey, "user-api-key header missing")
	expect(t, strings.Contains(got.body, `"title":"Synthetic Group"`), "body %s", got.body)
}

func TestRetryHonorsRetryAfterAndRecovers(t *testing.T) {
	var calls atomic.Int32
	c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			writeJSON(w, http.StatusTooManyRequests, `{"errors":{"code":"rate","title":"slow down"}}`)
			return
		}
		writeJSON(w, http.StatusCreated, groupOK)
	})
	_, err := c.CreateGroup(bg, "x")
	expect(t, err == nil, "expected recovery, got %v", err)
	expect(t, calls.Load() == 2 && len(*sleeps) == 1 && (*sleeps)[0] == 2*time.Second, "calls %d sleeps %v", calls.Load(), *sleeps)
}

func TestRetryExhaustedOn5xxWrapsUpstream(t *testing.T) {
	var calls atomic.Int32
	c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeJSON(w, http.StatusServiceUnavailable, `{"errors":{"code":"down"}}`)
	})
	_, err := c.CreateGroup(bg, "x")
	expect(t, errors.Is(err, pms.ErrUpstream), "err %v", err)
	expect(t, calls.Load() == 4, "attempts = %d, want 1 + 3 retries", calls.Load())
	expect(t, len(*sleeps) == 3 && (*sleeps)[0] == 500*time.Millisecond && (*sleeps)[1] == time.Second && (*sleeps)[2] == 2*time.Second, "backoff %v", *sleeps)
}

func TestNoRetryOnClientErrors(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{{400, nil}, {403, pms.ErrForbidden}, {404, pms.ErrNotFound}, {422, nil}}
	for _, tc := range cases {
		var calls atomic.Int32
		c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			writeJSON(w, tc.status, `{}`)
		})
		_, err := c.CreateGroup(bg, "x")
		expect(t, err != nil && calls.Load() == 1 && len(*sleeps) == 0, "status %d: err %v calls %d", tc.status, err, calls.Load())
		expect(t, tc.want == nil || errors.Is(err, tc.want), "status %d: err %v, want %v", tc.status, err, tc.want)
	}
}

func TestRetryAfterCappedAndNoRetryWhenDisabled(t *testing.T) {
	var calls atomic.Int32
	c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "3600")
			writeJSON(w, http.StatusTooManyRequests, `{}`)
			return
		}
		writeJSON(w, http.StatusCreated, groupOK)
	})
	_, err := c.CreateGroup(bg, "x")
	expect(t, err == nil && len(*sleeps) == 1 && (*sleeps)[0] == maxRetryAfter, "err %v sleeps %v", err, *sleeps)

	disabled, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusServiceUnavailable, `{}`) })
	disabled.MaxRetries = -1
	_, err = disabled.CreateGroup(bg, "x")
	expect(t, errors.Is(err, pms.ErrUpstream), "disabled retries: err %v", err)
}

func TestContextCancelStopsRetryWait(t *testing.T) {
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		cancel()
		writeJSON(w, http.StatusServiceUnavailable, `{}`)
	})
	c.Sleep = nil
	_, err := c.CreateGroup(ctx, "x")
	expect(t, errors.Is(err, context.Canceled) && calls.Load() == 1, "err %v calls %d", err, calls.Load())
}

func TestErrorsNeverLeakKeyOrGuestPII(t *testing.T) {
	body := `{"errors":{"code":"bad_guest","title":"key ` + testKey + ` rejected","details":{"mail":"test.guest@example.com","phone":"+1 555 0100"}}}`
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusUnauthorized, body) })
	_, err := c.CreateGroup(bg, "x")
	expect(t, errors.Is(err, pms.ErrForbidden), "err %v", err)
	msg := err.Error()
	for _, leak := range []string{testKey, "test.guest@example.com", "555 0100"} {
		expect(t, !strings.Contains(msg, leak), "error leaks %q: %s", leak, msg)
	}
	expect(t, strings.Contains(msg, "[redacted]"), "key not scrubbed: %s", msg)
}

func TestProvisionUpsertMethodSelection(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"new-p","type":"property","attributes":{}}}`)
	created, err := c.CreateProperty(bg, pms.Property{GroupID: "g-1", Title: "Hotel", Currency: "EUR", Timezone: "Europe/Prague"})
	expect(t, err == nil && created.ID == "new-p", "created %+v err %v", created, err)
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/properties", "create %s %s", got.method, got.uri)
	updated, err := c.CreateProperty(bg, pms.Property{ID: "p-1", Title: "Hotel"})
	expect(t, err == nil && updated.ID == "p-1", "updated %+v err %v", updated, err)
	got = <-ch
	expect(t, got.method == http.MethodPut && got.uri == "/api/v1/properties/p-1", "update %s %s", got.method, got.uri)
}

func TestRatePlanPayloadShape(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"rp-1","type":"rate_plan","attributes":{}}}`)
	rp, err := c.CreateRatePlan(bg, pms.RatePlan{PropertyID: "p-1", RoomTypeID: "rt-1", Title: "BAR", Currency: "EUR", Occupancy: 2})
	expect(t, err == nil && rp.ID == "rp-1", "rate plan %+v err %v", rp, err)
	body := (<-ch).body
	for _, want := range []string{`"sell_mode":"per_room"`, `"rate_mode":"manual"`, `"options":[{"occupancy":2,"is_primary":true,"rate":0}]`} {
		expect(t, strings.Contains(body, want), "body %s lacks %s", body, want)
	}
}

func TestOneTimeTokenRequestAndResponse(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"token":"tok-synthetic-1"}}`)
	s, err := c.CreateOneTimeToken(bg, "p-1", "g-1", "ops-user")
	expect(t, err == nil && s.Token == "tok-synthetic-1", "session %+v err %v", s, err)
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/auth/one_time_token", "request %s %s", got.method, got.uri)
	for _, want := range []string{`"property_id":"p-1"`, `"group_id":"g-1"`, `"username":"ops-user"`} {
		expect(t, strings.Contains(got.body, want), "body %s lacks %s", got.body, want)
	}
}

func TestChannelIFrameURLEscapesParams(t *testing.T) {
	raw := ChannelIFrameURL("https://staging.channex.io/", "tok&x=1", "p 1", "g/2", []string{"booking_com", "airbnb"})
	expect(t, strings.HasPrefix(raw, "https://staging.channex.io/auth/exchange?"), "url %s", raw)
	u, err := url.Parse(raw)
	expect(t, err == nil, "parse: %v", err)
	q := u.Query()
	expect(t, q.Get("oauth_session_key") == "tok&x=1" && q.Get("property_id") == "p 1" && q.Get("group_id") == "g/2", "params %v", q)
	expect(t, q.Get("channels") == "booking_com,airbnb" && q.Get("app_mode") == "headless", "params %v", q)
	expect(t, !strings.Contains(ChannelIFrameURL("https://staging.channex.io", "t", "p-1", "", nil), "group_id"), "empty group_id emitted")
}

func TestInstallApplicationBody(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	expect(t, c.InstallApplication(bg, "p-1", "app-1") == nil, "install failed")
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/applications/install", "request %s %s", got.method, got.uri)
	expect(t, strings.Contains(got.body, `"application_installation"`) && strings.Contains(got.body, `"application_code":"app-1"`), "body %s", got.body)
}

func TestProviderInterfaceSatisfied(t *testing.T) {
	var p pms.Provider = (*Client)(nil)
	_, ok := p.(*Client)
	expect(t, ok, "*Client does not satisfy pms.Provider")
}
