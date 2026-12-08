package channex

import (
	"context"
	"encoding/json"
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

const testKey = "synthetic-api-key-0123456789"

type captured struct {
	method, uri, body string
}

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

// recordingClient sends each request's method, URI and body to the returned channel.
func recordingClient(t *testing.T, status int, respBody string) (*Client, chan captured) {
	t.Helper()
	ch := make(chan captured, 8)
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ch <- captured{method: r.Method, uri: r.URL.RequestURI(), body: string(b)}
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
	ch := make(chan string, 1)
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("user-api-key"); got != testKey {
			t.Errorf("user-api-key header = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept header = %q", got)
		}
		b, _ := io.ReadAll(r.Body)
		ch <- r.Method + " " + r.URL.Path + " " + string(b)
		writeJSON(w, http.StatusCreated, `{"data":{"id":"g-1","type":"group","attributes":{}}}`)
	})
	g, err := c.CreateGroup(context.Background(), "Synthetic Group")
	if err != nil || g.ID != "g-1" {
		t.Fatalf("CreateGroup = %+v, %v", g, err)
	}
	got := <-ch
	if !strings.Contains(got, `POST /api/v1/groups {"group":{"title":"Synthetic Group"}}`) {
		t.Fatalf("request = %q", got)
	}
}

func TestRetryHonorsRetryAfterAndRecovers(t *testing.T) {
	var hits atomic.Int32
	c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			writeJSON(w, http.StatusTooManyRequests, `{"errors":{"code":"429","title":"slow down"}}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"data":{"id":"g-1","type":"group","attributes":{}}}`)
	})
	if _, err := c.CreateGroup(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != 2*time.Second {
		t.Fatalf("sleeps = %v, want [2s]", *sleeps)
	}
}

func TestRetryExhaustedOn5xxWrapsUpstream(t *testing.T) {
	var hits atomic.Int32
	c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeJSON(w, http.StatusServiceUnavailable, `{"errors":{"code":"503","title":"unavailable"}}`)
	})
	c.MaxRetries = 2
	_, err := c.CreateGroup(context.Background(), "x")
	if !errors.Is(err, pms.ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3", hits.Load())
	}
	if len(*sleeps) != 2 || (*sleeps)[0] != 500*time.Millisecond || (*sleeps)[1] != time.Second {
		t.Fatalf("sleeps = %v, want [500ms 1s]", *sleeps)
	}
}

func TestNoRetryOnClientErrors(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, nil},
		{http.StatusForbidden, pms.ErrForbidden},
		{http.StatusNotFound, pms.ErrNotFound},
		{http.StatusUnprocessableEntity, nil},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var hits atomic.Int32
			c, sleeps := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				writeJSON(w, tc.status, `{"errors":{"code":"x","title":"nope"}}`)
			})
			_, err := c.CreateGroup(context.Background(), "x")
			if err == nil {
				t.Fatal("expected error")
			}
			if hits.Load() != 1 || len(*sleeps) != 0 {
				t.Fatalf("hits = %d sleeps = %v, want a single attempt", hits.Load(), *sleeps)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRetryAfterCappedAndNoRetryWithDisabled(t *testing.T) {
	var hits atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "3600")
		writeJSON(w, http.StatusTooManyRequests, `{"errors":{"code":"429","title":"slow"}}`)
	})
	c.MaxRetries = -1
	if _, err := c.CreateGroup(context.Background(), "x"); !errors.Is(err, pms.ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d with retries disabled", hits.Load())
	}
	if d := backoff(1, time.Hour); d != maxRetryAfter {
		t.Fatalf("backoff with huge Retry-After = %v, want %v", d, maxRetryAfter)
	}
}

func TestContextCancelStopsRetryWait(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		writeJSON(w, http.StatusTooManyRequests, `{"errors":{"code":"429","title":"slow"}}`)
	})
	c.Sleep = nil
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.CreateGroup(ctx, "x")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("retry wait did not stop on context cancellation")
	}
}

func TestErrorsNeverLeakKeyOrGuestPII(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusUnprocessableEntity,
			`{"errors":{"code":"422","title":"Invalid for `+testKey+`","details":{"mail":["test.guest@example.com"]}}}`)
	})
	_, err := c.CreateGroup(context.Background(), "x")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, leak := range []string{testKey, "test.guest@example.com"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("error %q leaks %q", msg, leak)
		}
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 422 || apiErr.Code != "422" {
		t.Fatalf("APIError = %+v", apiErr)
	}
}

func TestProvisionUpsertMethodSelection(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"p-9","type":"property","attributes":{}}}`)
	ctx := context.Background()

	created, err := c.CreateProperty(ctx, pms.Property{Title: "Synthetic Hotel", GroupID: "g-1", Currency: "EUR", Timezone: "Europe/Prague"})
	if err != nil || created.ID != "p-9" {
		t.Fatalf("CreateProperty = %+v, %v", created, err)
	}
	if req := <-ch; req.method != http.MethodPost || req.uri != "/api/v1/properties" {
		t.Fatalf("unmapped request = %+v, want POST", req)
	}

	if _, err := c.CreateProperty(ctx, pms.Property{ID: "p 9/x", Title: "Synthetic Hotel"}); err != nil {
		t.Fatal(err)
	}
	if req := <-ch; req.method != http.MethodPut || req.uri != "/api/v1/properties/p%209%2Fx" {
		t.Fatalf("mapped request = %+v, want PUT with escaped id", req)
	}
}

func TestRatePlanPayloadShape(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"rp-1","type":"rate_plan","attributes":{}}}`)
	if _, err := c.CreateRatePlan(context.Background(), pms.RatePlan{PropertyID: "p-1", RoomTypeID: "rt-1", Title: "BAR", Currency: "EUR", Occupancy: 2}); err != nil {
		t.Fatal(err)
	}
	req := <-ch
	for _, want := range []string{`"sell_mode":"per_room"`, `"rate_mode":"manual"`, `"options":[{"occupancy":2,"is_primary":true,"rate":0}]`} {
		if !strings.Contains(req.body, want) {
			t.Fatalf("body %s missing %s", req.body, want)
		}
	}
}

func TestChannelIFrameURLEscapesParams(t *testing.T) {
	token := "tok&evil=1 #frag"
	raw := ChannelIFrameURL("https://staging.channex.io/", token, "p-1", "g-1", []string{"booking.com", "airbnb"})
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("oauth_session_key") != token {
		t.Fatalf("oauth_session_key = %q", q.Get("oauth_session_key"))
	}
	if q.Get("evil") != "" || q.Get("app_mode") != "headless" || q.Get("redirect_to") != "/channels" {
		t.Fatalf("query = %v", q)
	}
	if q.Get("channels") != "booking.com,airbnb" || q.Get("group_id") != "g-1" {
		t.Fatalf("query = %v", q)
	}
	if strings.Contains(raw, "//?") {
		t.Fatalf("double slash in %q", raw)
	}
}

func TestPushAvailabilityPayload(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	updates := []pms.AvailabilityUpdate{{PropertyID: "p-1", RoomTypeID: "rt-1", DateFrom: "2027-03-10", DateTo: "2027-03-12", Availability: 3}}
	if err := c.PushAvailability(context.Background(), updates); err != nil {
		t.Fatal(err)
	}
	req := <-ch
	want := `{"values":[{"property_id":"p-1","room_type_id":"rt-1","date_from":"2027-03-10","date_to":"2027-03-12","availability":3}]}`
	if req.method != http.MethodPost || req.uri != "/api/v1/availability" || req.body != want {
		t.Fatalf("request = %+v", req)
	}
	if err := c.PushAvailability(context.Background(), nil); err != nil {
		t.Fatal("empty push should be a no-op")
	}
}

func TestPushRestrictionsRateOnlyOmitsOtherFields(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	rate := int64(12000)
	updates := []pms.RestrictionUpdate{{PropertyID: "p-1", RatePlanID: "rp-1", DateFrom: "2027-03-10", DateTo: "2027-03-10", Rate: &rate}}
	if err := c.PushRestrictions(context.Background(), updates); err != nil {
		t.Fatal(err)
	}
	req := <-ch
	want := `{"values":[{"property_id":"p-1","rate_plan_id":"rp-1","date_from":"2027-03-10","date_to":"2027-03-10","rate":12000}]}`
	if req.uri != "/api/v1/restrictions" || req.body != want {
		t.Fatalf("body = %s", req.body)
	}
}

func TestGetRestrictionsRequiresFilter(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("request must not be sent without filter[restrictions]")
	})
	if _, err := c.GetRestrictions(context.Background(), "p-1", "2027-03-10", "2027-03-12", nil); err == nil {
		t.Fatal("expected error without fields")
	}
}

func TestGetAvailabilityAndRestrictionsParseRows(t *testing.T) {
	ch := make(chan string, 2)
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		ch <- r.URL.RawQuery
		if strings.HasSuffix(r.URL.Path, "availability") {
			writeJSON(w, http.StatusOK, `{"data":[{"id":"a1","type":"availability","attributes":{"property_id":"p-1","room_type_id":"rt-1","date":"2027-03-10","availability":4}}]}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"data":[{"id":"r1","type":"restriction","attributes":{"property_id":"p-1","rate_plan_id":"rp-1","date":"2027-03-10","rate":9900,"stop_sell":true}}]}`)
	})
	avail, err := c.GetAvailability(context.Background(), "p-1", "2027-03-10", "2027-03-10")
	if err != nil || len(avail) != 1 || avail[0].Availability != 4 || avail[0].DateTo != "2027-03-10" {
		t.Fatalf("availability = %+v, %v", avail, err)
	}
	if q := <-ch; !strings.Contains(q, "filter%5Bproperty_id%5D=p-1") {
		t.Fatalf("query = %s", q)
	}
	rests, err := c.GetRestrictions(context.Background(), "p-1", "2027-03-10", "2027-03-10", []string{"rate", "stop_sell"})
	if err != nil || len(rests) != 1 || *rests[0].Rate != 9900 || !*rests[0].StopSell || rests[0].MinStayArrival != nil {
		t.Fatalf("restrictions = %+v, %v", rests, err)
	}
	if q := <-ch; !strings.Contains(q, "filter%5Brestrictions%5D=rate%2Cstop_sell") {
		t.Fatalf("query = %s", q)
	}
}

func TestCompressAvailabilityMergesAndFiltersPast(t *testing.T) {
	day := func(d string, rt string, n int) pms.AvailabilityUpdate {
		return pms.AvailabilityUpdate{PropertyID: "p", RoomTypeID: rt, DateFrom: d, DateTo: d, Availability: n}
	}
	in := []pms.AvailabilityUpdate{
		day("2027-03-01", "rt", 5),
		day("2027-03-02", "rt", 5),
		day("2027-03-03", "rt", 5),
		day("2027-03-04", "rt", 2),
		day("2027-03-06", "rt", 2),
		day("2027-03-07", "other", 2),
		day("2027-03-08", "other", 2),
	}
	got := pms.CompressAvailability(in, "2027-03-02")
	if len(got) != 4 {
		t.Fatalf("got %d ranges: %+v", len(got), got)
	}
	if got[0].DateFrom != "2027-03-02" || got[0].DateTo != "2027-03-03" || got[0].Availability != 5 {
		t.Fatalf("first range = %+v", got[0])
	}
	if got[1].DateFrom != "2027-03-04" || got[1].DateTo != "2027-03-04" {
		t.Fatalf("gap must split runs: %+v", got[1])
	}
	if got[3].RoomTypeID != "other" || got[3].DateTo != "2027-03-08" {
		t.Fatalf("different room type must not merge: %+v", got[3])
	}
	if all := pms.CompressAvailability(in, ""); all[0].DateFrom != "2027-03-01" {
		t.Fatalf("empty today must keep past dates: %+v", all[0])
	}
}

func TestCompressRestrictionsKeepsOmittedFieldsNil(t *testing.T) {
	rate := int64(10000)
	in := []pms.RestrictionUpdate{
		{PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-04-01", DateTo: "2027-04-01", Rate: &rate},
		{PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-04-02", DateTo: "2027-04-02", Rate: &rate},
		{PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-04-03", DateTo: "2027-04-03", Rate: &rate, StopSell: boolPtr(true)},
	}
	got := pms.CompressRestrictions(in, "")
	if len(got) != 2 || got[0].DateTo != "2027-04-02" || got[0].StopSell != nil {
		t.Fatalf("got %+v", got)
	}
	if !*got[1].StopSell || got[1].DateFrom != "2027-04-03" {
		t.Fatalf("second run = %+v", got[1])
	}
}

func boolPtr(b bool) *bool { return &b }

func TestBookingRevisionUnmaskedParse(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, readFixture(t, "booking_revision.json"))
	})
	rev, err := c.GetBookingRevision(context.Background(), "5f1c2a00-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if rev.ID != "5f1c2a00-0000-4000-8000-000000000001" || rev.OTAName != "BookingCom" || rev.Amount != "330.00" {
		t.Fatalf("revision = %+v", rev)
	}
	if rev.Customer.Mail != "test.guest@example.com" || rev.Customer.HasMaskedContact() {
		t.Fatalf("customer should be unmasked before ACK: %+v", rev.Customer)
	}
	if len(rev.Rooms) != 2 || rev.Rooms[0].IsCancelled || !rev.Rooms[1].IsCancelled {
		t.Fatalf("rooms = %+v", rev.Rooms)
	}
	if rev.Rooms[1].Occupancy != (pms.Occupancy{Adults: 1, Children: 1}) {
		t.Fatalf("occupancy = %+v", rev.Rooms[1].Occupancy)
	}
}

func TestBookingRevisionMaskedDetected(t *testing.T) {
	masked := strings.NewReplacer(
		`"mail": "test.guest@example.com"`, `"mail": "***"`,
		`"phone": "+1 555 0100"`, `"phone": "***"`,
	).Replace(readFixture(t, "booking_revision.json"))
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, masked)
	})
	rev, err := c.GetBookingRevision(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if !rev.Customer.HasMaskedContact() {
		t.Fatalf("masked customer not detected: %+v", rev.Customer)
	}
}

func TestMaskedContactTable(t *testing.T) {
	cases := []struct {
		name string
		g    pms.GuestContact
		want bool
	}{
		{"clear", pms.GuestContact{Mail: "a@example.com", Phone: "+1 555 0100"}, false},
		{"mail masked", pms.GuestContact{Mail: "***"}, true},
		{"address masked", pms.GuestContact{Address: "***", Country: "CZ"}, true},
		{"empty", pms.GuestContact{}, false},
	}
	for _, tc := range cases {
		if got := tc.g.HasMaskedContact(); got != tc.want {
			t.Errorf("%s: HasMaskedContact = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAckBookingRevisionPath(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	if err := c.AckBookingRevision(context.Background(), "rev 1"); err != nil {
		t.Fatal(err)
	}
	if req := <-ch; req.method != http.MethodPost || req.uri != "/api/v1/booking_revisions/rev%201/ack" {
		t.Fatalf("request = %+v", req)
	}
}

func TestBookingFeedQueryAndMultiRoom(t *testing.T) {
	body := `{"data":[{"id":"r-1","type":"booking_revision","attributes":{"property_id":"p-1","rooms":[{"room_type_id":"rt-1","occupancy":{"adults":2}},{"room_type_id":"rt-2","is_cancelled":true}]}}]}`
	c, ch := recordingClient(t, http.StatusOK, body)
	revs, err := c.ListBookingRevisionsFeed(context.Background(), "p-1")
	if err != nil || len(revs) != 1 || len(revs[0].Rooms) != 2 || revs[0].Rooms[0].Occupancy.Adults != 2 {
		t.Fatalf("feed = %+v, %v", revs, err)
	}
	if req := <-ch; req.uri != "/api/v1/booking_revisions/feed?filter%5Bproperty_id%5D=p-1" {
		t.Fatalf("uri = %s", req.uri)
	}
}

func TestMessageThreadsFixtureAndMessages(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, readFixture(t, "message_thread.json"))
	})
	threads, err := c.ListMessageThreads(context.Background(), "p-1")
	if err != nil || len(threads) != 2 {
		t.Fatalf("threads = %+v, %v", threads, err)
	}
	if threads[0].BookingID == "" || threads[1].BookingID != "" || threads[1].OTAName != "Airbnb" {
		t.Fatalf("threads = %+v", threads)
	}

	msgCh := make(chan captured, 2)
	c2, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		msgCh <- captured{method: r.Method, uri: r.URL.Path, body: string(b)}
		writeJSON(w, http.StatusOK, `{"data":[{"id":"m-1","type":"message","attributes":{"sender":"guest","message":"Synthetic hello","inserted_at":"2027-03-01T10:00:00Z"}}]}`)
	})
	msgs, err := c2.ListThreadMessages(context.Background(), "t-1")
	if err != nil || len(msgs) != 1 || msgs[0].Body != "Synthetic hello" || msgs[0].ThreadID != "t-1" {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	if req := <-msgCh; req.uri != "/api/v1/message_threads/t-1/messages" || req.method != http.MethodGet {
		t.Fatalf("request = %+v", req)
	}
	if err := c2.SendThreadMessage(context.Background(), "t-1", "Synthetic reply"); err != nil {
		t.Fatal(err)
	}
	if req := <-msgCh; req.method != http.MethodPost || !strings.Contains(req.body, `"message":{"message":"Synthetic reply"}`) {
		t.Fatalf("send request = %+v", req)
	}
}

func TestReviewsListAndReply(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":[{"id":"e-1","type":"review","attributes":{"property_id":"p-1","ota_name":"Airbnb","score":9,"comment":"Synthetic review."}}]}`)
	revs, err := c.ListReviews(context.Background(), "p-1")
	if err != nil || len(revs) != 1 || revs[0].ID != "e-1" || revs[0].Score != 9 {
		t.Fatalf("reviews = %+v, %v", revs, err)
	}
	<-ch
	if err := c.ReplyReview(context.Background(), "e-1", "Thanks"); err != nil {
		t.Fatal(err)
	}
	if req := <-ch; req.uri != "/api/v1/reviews/e-1/reply" || !strings.Contains(req.body, "Thanks") {
		t.Fatalf("reply request = %+v", req)
	}
}

func TestOneTimeTokenAndInstall(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"s-1","type":"one_time_token","attributes":{"token":"synthetic-token"}}}`)
	sess, err := c.CreateOneTimeToken(context.Background())
	if err != nil || sess.Token != "synthetic-token" {
		t.Fatalf("token = %+v, %v", sess, err)
	}
	if req := <-ch; req.uri != oneTimeTokenPath {
		t.Fatalf("token uri = %s", req.uri)
	}
	if err := c.InstallApplication(context.Background(), "p-1", "app-1"); err != nil {
		t.Fatal(err)
	}
	if req := <-ch; req.uri != "/api/v1/applications/install" || !strings.Contains(req.body, `"property_id":"p-1"`) {
		t.Fatalf("install request = %+v", req)
	}
}

func TestVerifyWebhookSignature(t *testing.T) {
	const secret = "synthetic-webhook-secret"
	body := []byte(`{"event":"review"}`)
	valid := hmacHex(secret, body)
	cases := []struct {
		name, secret, sig string
		body              []byte
		want              bool
	}{
		{"raw hex", secret, valid, body, true},
		{"sha256 prefix", secret, "sha256=" + valid, body, true},
		{"tampered body", secret, valid, []byte(`{"event":"review2"}`), false},
		{"wrong secret", "other", valid, body, false},
		{"empty secret", "", valid, body, false},
		{"empty sig", secret, "", body, false},
		{"malformed hex", secret, "zz-not-hex", body, false},
		{"truncated", secret, valid[:10], body, false},
	}
	for _, tc := range cases {
		if got := VerifyWebhookSignature(tc.secret, tc.sig, tc.body); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseWebhookEventFixture(t *testing.T) {
	ev, err := ParseWebhookEvent([]byte(readFixture(t, "review_webhook.json")))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Event != "review" || ev.ObjectID != "5f1c2a00-0000-4000-8000-0000000000e1" || ev.PropertyID == "" {
		t.Fatalf("event = %+v", ev)
	}
	if _, err := ParseWebhookEvent([]byte(`{"event":"unknown_thing"}`)); err == nil {
		t.Fatal("expected unsupported event error")
	}
	if _, err := ParseWebhookEvent([]byte(`not json`)); err == nil {
		t.Fatal("expected malformed body error")
	}
}

func TestProviderInterfaceSatisfied(t *testing.T) {
	var _ pms.Provider = (*Client)(nil)
}

func hmacHex(secret string, body []byte) string {
	return hexEncode(hmacSHA256([]byte(secret), body))
}

func (c captured) String() string {
	b, _ := json.Marshal(c)
	return string(b)
}
