package pms_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
)

const revPrefix = "/api/v1/booking_revisions/"

var (
	startAt         = time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	restrictionKeys = []string{"rate", "min_stay_arrival", "min_stay_through", "max_stay", "closed_to_arrival", "closed_to_departure", "stop_sell"}
)

// world is the in-memory outbox, inventory and booking store. It records the
// order of persistence and ACK events so the tests can assert PII-before-ACK.
type world struct {
	mu     sync.Mutex
	now    time.Time
	ev     []string
	rows   []*ariRow
	inv    map[string]int
	booked map[string]bool
	filed  map[string]bool
	acked  map[string]bool
	stored []pms.BookingInput
	codes  []string
}

type ariRow struct {
	it pms.ARIOutboxItem
	at time.Time
}

func newWorld() *world {
	return &world{now: startAt, inv: map[string]int{}, booked: map[string]bool{}, filed: map[string]bool{}, acked: map[string]bool{}}
}

func (w *world) Now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *world) Sleep(_ context.Context, d time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = w.now.Add(d)
	return nil
}

func (w *world) snapshot() ([]string, []string, []pms.BookingInput) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.ev), slices.Clone(w.codes), slices.Clone(w.stored)
}

func (w *world) logEvent(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ev = append(w.ev, s)
}

func (w *world) add(kind string, payload any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.addLocked(kind, payload)
}

func (w *world) addLocked(kind string, payload any) {
	b, _ := json.Marshal(payload)
	id := int64(len(w.rows) + 1)
	w.rows = append(w.rows, &ariRow{it: pms.ARIOutboxItem{ID: id, OwnerUserID: 7, ApartmentID: 1, Kind: kind, PayloadJSON: string(b), State: "pending"}, at: w.now})
}

func (w *world) find(id int64) *ariRow {
	for _, r := range w.rows {
		if r.it.ID == id {
			return r
		}
	}
	return nil
}

func (w *world) Pending(_ context.Context, now time.Time, limit int) ([]pms.ARIOutboxItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []pms.ARIOutboxItem
	for _, r := range w.rows {
		if r.it.State == "pending" && !r.at.After(now) && len(out) < limit {
			out = append(out, r.it)
		}
	}
	return out, nil
}

func (w *world) MarkPushing(_ context.Context, ids []int64, _ time.Time) ([]int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var got []int64
	for _, r := range w.rows {
		if r.it.State == "pending" && slices.Contains(ids, r.it.ID) {
			r.it.State = "pushing"
			got = append(got, r.it.ID)
		}
	}
	return got, nil
}

func (w *world) ReleaseStale(_ context.Context, _ []int64) ([]int64, error) {
	return nil, nil
}

func (w *world) MarkSynced(_ context.Context, ids []int64, _ time.Time, _ bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.rows {
		if slices.Contains(ids, r.it.ID) {
			r.it.State = "synced"
		}
	}
	return nil
}

func (w *world) Retry(_ context.Context, id int64, attempts int, at time.Time, msg string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.find(id)
	r.it.State, r.it.Attempts, r.it.LastError, r.at = "pending", attempts, msg, at
	return nil
}

func (w *world) Fail(_ context.Context, id int64, attempts int, msg string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.find(id)
	r.it.State, r.it.Attempts, r.it.LastError = "failed", attempts, msg
	return nil
}

func (w *world) RaiseException(_ context.Context, _ int64, code, _, _ string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.codes = append(w.codes, code)
	return nil
}

func (w *world) ResolveProperty(_ context.Context, _, ext string) (pms.PropertyRef, bool, error) {
	return pms.PropertyRef{OwnerUserID: 7, ApartmentID: 1}, ext == "P1", nil
}

func (w *world) IsAcked(_ context.Context, _ int64, id string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.acked[id], nil
}

func (w *world) FindBooking(_ context.Context, _ int64, _, bid string) (pms.ExistingBooking, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return pms.ExistingBooking{Found: w.booked[bid], AlreadyFiledSent: w.filed[bid]}, nil
}

// UpsertFromRevision decrements inventory only for new bookings. A filed-stay
// conflict is recorded but never touches inventory or the reservation.
func (w *world) UpsertFromRevision(_ context.Context, in pms.BookingInput) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stored = append(w.stored, in)
	w.booked[in.Revision.BookingID] = true
	for _, e := range in.Exceptions {
		w.codes = append(w.codes, e.Code)
	}
	tag := "upsert:" + in.Revision.ID
	if in.FiledConflict {
		tag += ":filed_conflict"
	} else if in.Revision.Status == "new" {
		w.decrement(in.Revision)
	}
	w.ev = append(w.ev, tag)
	return nil
}

// decrement enqueues one raw single-date availability row per night. Values may go
// negative: the ARI worker, not the writer, clamps them to zero.
func (w *world) decrement(rev pms.BookingRevision) {
	for _, room := range rev.Rooms {
		for d := room.CheckIn; d < room.CheckOut; d = nextDay(d) {
			w.inv[d]--
			w.addLocked("availability", []pms.AvailabilityUpdate{{PropertyID: "P1", RoomTypeID: room.RoomTypeID, DateFrom: d, DateTo: d, Availability: w.inv[d]}})
		}
	}
}

func (w *world) MarkAcked(_ context.Context, _ int64, id string, _ time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.acked[id] = true
	w.ev = append(w.ev, "marked:"+id)
	return nil
}

// channexMock serves the Channex endpoints the certification flow touches and
// asserts wire-level invariants on every ARI request.
type channexMock struct {
	t        *testing.T
	w        *world
	mu       sync.Mutex
	feed     []pms.BookingRevision
	all      map[string]pms.BookingRevision
	avail    [][]map[string]any
	restr    [][]map[string]any
	arrivals []time.Time
}

func (m *channexMock) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && (p == "/api/v1/availability" || p == "/api/v1/restrictions"):
		m.recordARI(rw, r)
	case r.Method == http.MethodGet && p == revPrefix+"feed":
		m.serveFeed(rw)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/ack"):
		m.ack(rw, strings.TrimSuffix(strings.TrimPrefix(p, revPrefix), "/ack"))
	case r.Method == http.MethodGet && strings.HasPrefix(p, revPrefix):
		m.serveOne(rw, r, strings.TrimPrefix(p, revPrefix))
	default:
		http.NotFound(rw, r)
	}
}

func (m *channexMock) recordARI(rw http.ResponseWriter, r *http.Request) {
	var body struct {
		Values []map[string]any `json:"values"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		m.t.Errorf("bad ARI body: %v", err)
	}
	today := m.w.Now().UTC().Format(time.DateOnly)
	isAvail := r.URL.Path == "/api/v1/availability"
	for _, v := range body.Values {
		if from, _ := v["date_from"].(string); from < today {
			m.t.Errorf("past date sent: %v", v)
		}
		if rate, ok := v["rate"].(float64); ok && rate != math.Trunc(rate) {
			m.t.Errorf("rate not in minor units: %v", v)
		}
		if isAvail {
			for _, k := range restrictionKeys {
				if _, ok := v[k]; ok {
					m.t.Errorf("availability payload carries restriction key %q", k)
				}
			}
		} else if _, ok := v["availability"]; ok {
			m.t.Errorf("restriction payload carries availability: %v", v)
		}
	}
	now := m.w.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.arrivals = append(m.arrivals, now)
	if isAvail {
		m.avail = append(m.avail, body.Values)
	} else {
		m.restr = append(m.restr, body.Values)
	}
	writeJSON(rw, map[string]any{})
}

func (m *channexMock) push(revs ...pms.BookingRevision) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rev := range revs {
		m.feed = append(m.feed, rev)
		m.all[rev.ID] = rev
	}
}

func (m *channexMock) serveFeed(rw http.ResponseWriter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := []map[string]any{}
	for _, rev := range m.feed {
		items = append(items, map[string]any{"id": rev.ID, "type": "booking_revision", "attributes": rev})
	}
	writeJSON(rw, map[string]any{"data": items})
}

func (m *channexMock) serveOne(rw http.ResponseWriter, r *http.Request, id string) {
	m.mu.Lock()
	rev, ok := m.all[id]
	m.mu.Unlock()
	if !ok {
		http.NotFound(rw, r)
		return
	}
	writeJSON(rw, map[string]any{"data": map[string]any{"id": id, "type": "booking_revision", "attributes": rev}})
}

func (m *channexMock) ack(rw http.ResponseWriter, id string) {
	m.mu.Lock()
	var kept []pms.BookingRevision
	for _, rev := range m.feed {
		if rev.ID != id {
			kept = append(kept, rev)
		}
	}
	m.feed = kept
	m.mu.Unlock()
	m.w.logEvent("ack:" + id)
	writeJSON(rw, map[string]any{})
}

func (m *channexMock) availability() [][]map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.avail)
}

func (m *channexMock) restrictions() [][]map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.restr)
}

func (m *channexMock) arrivalTimes() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.arrivals)
}

func writeJSON(rw http.ResponseWriter, v any) {
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(v)
}

type rig struct {
	w      *world
	m      *channexMock
	c      *channex.Client
	worker *pms.ARIWorker
	ing    *pms.BookingIngestor
}

func newRig(t *testing.T) *rig {
	t.Helper()
	w := newWorld()
	m := &channexMock{t: t, w: w, all: map[string]pms.BookingRevision{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	c := &channex.Client{BaseURL: srv.URL, APIKey: "test-key", HTTPClient: srv.Client(), MaxRetries: -1,
		Sleep: func(context.Context, time.Duration) error { return nil }}
	lim := pms.NewRateLimiter(20, time.Minute)
	lim.Now, lim.Sleep = w.Now, w.Sleep
	return &rig{
		w: w, m: m, c: c,
		worker: &pms.ARIWorker{Queue: w, Pusher: c, Exceptions: w, Limiter: lim, Now: w.Now},
		ing:    &pms.BookingIngestor{Provider: c, Resolver: w, Writer: w, Exceptions: w, ProviderName: "channex", Now: w.Now},
	}
}

func drain(t *testing.T, r *rig) {
	t.Helper()
	if err := r.worker.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func poll(t *testing.T, r *rig) {
	t.Helper()
	if _, failed, err := r.ing.PollUnackedFeed(context.Background()); err != nil || failed > 0 {
		t.Fatalf("poll: failed=%d err=%v", failed, err)
	}
}

// same compares got and want as JSON values, so key order and number formatting do not matter.
func same(t *testing.T, got any, want string) {
	t.Helper()
	var g, w any
	b, _ := json.Marshal(got)
	_ = json.Unmarshal(b, &g)
	_ = json.Unmarshal([]byte(want), &w)
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got %s\nwant %s", b, want)
	}
}

func revision(id, booking, status, from, to string) pms.BookingRevision {
	return pms.BookingRevision{ID: id, BookingID: booking, PropertyID: "P1", Status: status, Currency: "CZK", Amount: "230.00",
		ArrivalDate: from, DepartureDate: to,
		Customer: pms.GuestContact{Name: "Test", Surname: "Guest", Mail: "guest@example.test", Phone: "+420000000000", Country: "DE", Language: "de"},
		Rooms: []pms.RoomStay{{RoomTypeID: "RT1", RatePlanID: "RP-BAR", BookingRoomID: "BR-" + id, CheckIn: from, CheckOut: to,
			Amount: "230.00", Days: map[string]string{}, Occupancy: pms.Occupancy{Adults: 2}}}}
}

func nextDay(s string) string {
	d, _ := time.Parse(time.DateOnly, s)
	return d.AddDate(0, 0, 1).Format(time.DateOnly)
}

func ptr[T any](v T) *T { return &v }

func has(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

// Scenario 1: rate-only and min-stay/CTA/CTD updates batch into one restrictions
// request with partial fields, minor-unit rates, past dates stripped, and
// availability sent separately.
func TestCertificationMultiRateRestrictions(t *testing.T) {
	r := newRig(t)
	r.w.add("availability", []pms.AvailabilityUpdate{{PropertyID: "P1", RoomTypeID: "RT1", DateFrom: "2026-12-10", DateTo: "2026-12-10", Availability: 3}})
	r.w.add("restrictions", []pms.RestrictionUpdate{{PropertyID: "P1", RatePlanID: "RP-BAR", DateFrom: "2026-12-10", DateTo: "2026-12-10", Rate: ptr(int64(12345))}})
	r.w.add("restrictions", []pms.RestrictionUpdate{{PropertyID: "P1", RatePlanID: "RP-NR", DateFrom: "2026-12-11", DateTo: "2026-12-12", MinStayArrival: ptr(2), ClosedToArrival: ptr(true), ClosedToDeparture: ptr(false)}})
	r.w.add("restrictions", []pms.RestrictionUpdate{{PropertyID: "P1", RatePlanID: "RP-BAR", DateFrom: "2026-12-01", DateTo: "2026-12-01", Rate: ptr(int64(9999))}})
	drain(t, r)
	same(t, r.m.availability(), `[[{"property_id":"P1","room_type_id":"RT1","date_from":"2026-12-10","date_to":"2026-12-10","availability":3}]]`)
	same(t, r.m.restrictions(), `[[{"property_id":"P1","rate_plan_id":"RP-BAR","date_from":"2026-12-10","date_to":"2026-12-10","rate":12345},`+
		`{"property_id":"P1","rate_plan_id":"RP-NR","date_from":"2026-12-11","date_to":"2026-12-12","min_stay_arrival":2,"closed_to_arrival":true,"closed_to_departure":false}]]`)
}

// Scenario 2: a new booking decrements each night, clamps negatives to zero, and
// run-length compresses equal consecutive nights.
func TestCertificationSingleDateAvailabilityDecrement(t *testing.T) {
	r := newRig(t)
	r.w.inv = map[string]int{"2026-12-10": 3, "2026-12-11": 3, "2026-12-12": 0}
	r.m.push(revision("R-S2", "B-S2", "new", "2026-12-10", "2026-12-13"))
	poll(t, r)
	drain(t, r)
	same(t, r.m.availability(), `[[`+
		`{"property_id":"P1","room_type_id":"RT1","date_from":"2026-12-10","date_to":"2026-12-11","availability":2},`+
		`{"property_id":"P1","room_type_id":"RT1","date_from":"2026-12-12","date_to":"2026-12-12","availability":0}]]`)
}

// Scenario 3: new, modified and cancelled revisions. Guest data is persisted before
// each ACK, a filed stay is flagged but never changed, and a duplicate is a no-op.
func TestCertificationBookingRevisionLifecycle(t *testing.T) {
	r := newRig(t)
	r.m.push(revision("R1", "B1", "new", "2026-12-14", "2026-12-16"))
	poll(t, r)
	r.w.filed["B1"] = true
	r.m.push(revision("R2", "B1", "modified", "2026-12-14", "2026-12-16"))
	poll(t, r)
	r.m.push(revision("R3", "B1", "cancelled", "2026-12-14", "2026-12-16"))
	poll(t, r)
	r.m.push(revision("R1", "B1", "new", "2026-12-14", "2026-12-16"))
	poll(t, r)
	ev, codes, stored := r.w.snapshot()
	same(t, ev, `["upsert:R1","ack:R1","marked:R1","upsert:R2:filed_conflict","ack:R2","marked:R2","upsert:R3:filed_conflict","ack:R3","marked:R3"]`)
	same(t, codes, `["pms_filed_stay_changed","pms_filed_stay_changed"]`)
	if len(stored) == 0 || stored[0].Revision.Customer.Mail == "" || stored[0].FiledConflict {
		t.Fatal("first revision was not persisted with guest contact before ACK")
	}
	got, err := r.c.GetBookingRevision(context.Background(), "R2")
	if err != nil || got.BookingID != "B1" || got.Status != "modified" {
		t.Fatalf("GET booking_revisions/R2: got %+v, err %v", got, err)
	}
}

// Scenario 4: strict rolling 60-second sliding window caps ARI pushes at <= 20
// in ANY rolling minute. The first 20 go out immediately; the 21st waits until
// the first timestamp exits the 60-second window.
func TestCertificationARIRateLimitSustained(t *testing.T) {
	r := newRig(t)
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 25; i++ {
		d := day.AddDate(0, 0, i).Format(time.DateOnly)
		if i%2 == 0 {
			r.w.add("availability", []pms.AvailabilityUpdate{{PropertyID: "P1", RoomTypeID: "RT1", DateFrom: d, DateTo: d, Availability: 1}})
		} else {
			r.w.add("restrictions", []pms.RestrictionUpdate{{PropertyID: "P1", RatePlanID: "RP-BAR", DateFrom: d, DateTo: d, Rate: ptr(int64(10000 + i))}})
		}
	}
	drain(t, r)
	arr := r.m.arrivalTimes()
	if len(arr) != 25 {
		t.Fatalf("sent %d ARI requests, want 25", len(arr))
	}
	if gap := arr[20].Sub(arr[0]); gap < time.Minute {
		t.Fatalf("21st request arrived %v after 1st, want >= 1m rolling window", gap)
	}
	for i, ts := range arr {
		end := ts.Add(time.Minute)
		n := 0
		for j := i; j < len(arr) && arr[j].Before(end); j++ {
			n++
		}
		if n > 20 {
			t.Fatalf("rolling 60s window from request %d held %d requests, want <= 20", i, n)
		}
	}
}
