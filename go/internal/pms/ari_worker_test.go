package pms

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

var ariT0 = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

type fakeClock struct {
	now   time.Time
	slept []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.slept = append(c.slept, d)
	c.now = c.now.Add(d)
	return nil
}

type fakeARIQueue struct {
	clock      *fakeClock
	rows       []*ARIOutboxItem
	avail      map[int64]time.Time
	retries    []time.Duration
	maps       map[int64]*PropertyMapRecord
	claimedGen map[int64]int64
}

func (q *fakeARIQueue) VerifyingPropertyMaps(_ context.Context) ([]PropertyMapRecord, error) {
	var out []PropertyMapRecord
	for _, m := range q.maps {
		if m.Status == "verifying" {
			out = append(out, *m)
		}
	}
	return out, nil
}

func (q *fakeARIQueue) MarkPropertyMapActiveGen(_ context.Context, _, apt, gen int64, _ time.Time) error {
	if m := q.maps[apt]; m != nil && m.Status == "verifying" && m.ReconnectGen == gen {
		m.Status = "active"
	}
	return nil
}

func (q *fakeARIQueue) MarkPropertyMapErrorGen(_ context.Context, _, apt, gen int64, msg string, _ time.Time) (bool, error) {
	if m := q.maps[apt]; m != nil && m.ReconnectGen == gen {
		m.Status, m.LastError = "error", msg
		return true, nil
	}
	return false, nil
}

func (q *fakeARIQueue) ReleaseStale(_ context.Context, _ []int64) ([]int64, error) {
	return nil, nil
}

func (q *fakeARIQueue) MarkPropertyMapError(_ context.Context, _, apt int64, msg string, _ time.Time) error {
	if m := q.maps[apt]; m != nil {
		m.Status, m.LastError = "error", msg
	}
	return nil
}

// MarkPropertyMapErrorForOutbox fences the demotion on the outbox row's
// claimed_reconnect_gen so a reconnect that landed between ReleaseStale and
// this call does not demote the fresh generation.
func (q *fakeARIQueue) MarkPropertyMapErrorForOutbox(_ context.Context, outboxID int64, msg string, _ time.Time) (bool, error) {
	r := q.find(outboxID)
	if r == nil {
		return false, nil
	}
	m := q.maps[r.ApartmentID]
	if m == nil {
		return false, nil
	}
	claimed, ok := q.claimedGen[outboxID]
	if !ok || m.ReconnectGen != claimed {
		return false, nil
	}
	m.Status, m.LastError = "error", msg
	return true, nil
}

func newFakeQueue(c *fakeClock, rows ...ARIOutboxItem) *fakeARIQueue {
	q := &fakeARIQueue{clock: c, avail: map[int64]time.Time{}}
	for i := range rows {
		r := rows[i]
		q.rows = append(q.rows, &r)
		q.avail[r.ID] = c.now
	}
	return q
}

func (q *fakeARIQueue) find(id int64) *ARIOutboxItem {
	for _, r := range q.rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (q *fakeARIQueue) Pending(_ context.Context, now time.Time, _ int) ([]ARIOutboxItem, error) {
	var out []ARIOutboxItem
	for _, r := range q.rows {
		if r.State == "pending" && !q.avail[r.ID].After(now) {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (q *fakeARIQueue) MarkPushing(_ context.Context, ids []int64, _ time.Time) ([]int64, error) {
	var claimed []int64
	for _, id := range ids {
		if r := q.find(id); r != nil && r.State == "pending" {
			r.State = "pushing"
			if q.claimedGen == nil {
				q.claimedGen = map[int64]int64{}
			}
			if m := q.maps[r.ApartmentID]; m != nil {
				q.claimedGen[id] = m.ReconnectGen
			}
			claimed = append(claimed, id)
		}
	}
	return claimed, nil
}

func (q *fakeARIQueue) MarkSynced(_ context.Context, ids []int64, _ time.Time, verified bool) error {
	for _, id := range ids {
		r := q.find(id)
		r.State = "synced"
		if m := q.maps[r.ApartmentID]; verified && m != nil && m.Status == "verifying" {
			m.Status = "active"
		}
	}
	return nil
}

func (q *fakeARIQueue) Retry(_ context.Context, id int64, attempts int, at time.Time, msg string) error {
	r := q.find(id)
	r.State, r.Attempts, r.LastError = "pending", attempts, msg
	q.avail[id] = at
	q.retries = append(q.retries, at.Sub(q.clock.now))
	return nil
}

func (q *fakeARIQueue) Fail(_ context.Context, id int64, attempts int, msg string) error {
	r := q.find(id)
	r.State, r.Attempts, r.LastError = "failed", attempts, msg
	return nil
}

type fakePusher struct {
	avail    [][]AvailabilityUpdate
	restr    [][]RestrictionUpdate
	errs     []error
	always   error
	probeErr error
	probes   []string
}

func (p *fakePusher) GetAvailability(_ context.Context, propertyID, _, _ string) ([]AvailabilityUpdate, error) {
	p.probes = append(p.probes, propertyID)
	return nil, p.probeErr
}

func (p *fakePusher) next() error {
	if len(p.errs) > 0 {
		e := p.errs[0]
		p.errs = p.errs[1:]
		return e
	}
	return p.always
}

func (p *fakePusher) PushAvailability(_ context.Context, u []AvailabilityUpdate) error {
	p.avail = append(p.avail, u)
	return p.next()
}

func (p *fakePusher) PushRestrictions(_ context.Context, u []RestrictionUpdate) error {
	p.restr = append(p.restr, u)
	return p.next()
}

type fakeExc struct{ codes []string }

func (e *fakeExc) RaiseException(_ context.Context, _ int64, code, _, _ string) error {
	e.codes = append(e.codes, code)
	return nil
}

func availRow(id, apt int64, from, to string, v int) ARIOutboxItem {
	payload, _ := json.Marshal([]AvailabilityUpdate{{PropertyID: "p", RoomTypeID: "rt", DateFrom: from, DateTo: to, Availability: v}})
	return ARIOutboxItem{ID: id, OwnerUserID: 7, ApartmentID: apt, Kind: ariKindAvail, PayloadJSON: string(payload), State: "pending"}
}

func restrRow(id, apt int64, day string) ARIOutboxItem {
	rate := int64(1000)
	payload, _ := json.Marshal([]RestrictionUpdate{{PropertyID: "p", RatePlanID: "rp", DateFrom: day, DateTo: day, Rate: &rate}})
	return ARIOutboxItem{ID: id, OwnerUserID: 7, ApartmentID: apt, Kind: ariKindRestr, PayloadJSON: string(payload), State: "pending"}
}

func newARIWorker(c *fakeClock, q *fakeARIQueue, p *fakePusher, e *fakeExc) *ARIWorker {
	lim := NewRateLimiter(20, 60*time.Second)
	lim.Now, lim.Sleep = c.Now, c.Sleep
	return &ARIWorker{Queue: q, Pusher: p, Exceptions: e, Limiter: lim, Now: c.Now}
}

func TestARIForbiddenRequeuesRowsWithoutFailing(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 3, "2026-12-20", "2026-12-21", 1))
	q.maps = map[int64]*PropertyMapRecord{3: {ApartmentID: 3, OwnerUserID: 7, Provider: "channex",
		ExternalPropertyID: "p3", Status: "active", ReconnectGen: 1}}
	p := &fakePusher{always: ErrForbidden}
	e := &fakeExc{}
	w := newARIWorker(c, q, p, e)
	retry, err := w.pushBatch(context.Background(), []ARIOutboxItem{*q.find(1)}, time.Now())
	if err != nil || !retry {
		t.Fatalf("pushBatch retry=%v err=%v, want retry=true err=nil", retry, err)
	}
	if r := q.find(1); r.State != "pending" {
		t.Fatalf("row state after 403 = %q, want pending (recoverable hold)", r.State)
	}
	if got := q.maps[3].Status; got != "error" {
		t.Fatalf("map status %q after 403 push with current gen, want error", got)
	}
	if len(e.codes) != 1 || e.codes[0] != "pms_channel_reconnect" {
		t.Fatalf("exception codes = %v, want [pms_channel_reconnect]", e.codes)
	}
}

// TestARIForbiddenFromOlderGenerationSkipsDemotion covers the millisecond
// window between ReleaseStale and MarkPropertyMapError: if a fresh reconnect
// bumps reconnect_gen after the outbox row was claimed, a stale 403 push must
// not demote the fresh generation and must not raise pms_channel_reconnect.
// Driven by fencedARIQueue, which bumps reconnect_gen between ReleaseStale and
// MarkPropertyMapErrorForOutbox.
func TestARIForbiddenFromOlderGenerationSkipsDemotion(t *testing.T) {
	c := &fakeClock{now: ariT0}
	inner := newFakeQueue(c, availRow(1, 3, "2026-12-20", "2026-12-21", 1))
	inner.maps = map[int64]*PropertyMapRecord{3: {ApartmentID: 3, OwnerUserID: 7, Provider: "channex",
		ExternalPropertyID: "p3", Status: "active", ReconnectGen: 1}}
	q := &fencedARIQueue{fakeARIQueue: inner, bumpTo: 2}
	p := &fakePusher{always: ErrForbidden}
	e := &fakeExc{}
	w := newARIWorker(c, inner, p, e)
	w.Queue = q
	retry, err := w.pushBatch(context.Background(), []ARIOutboxItem{*inner.find(1)}, time.Now())
	if err != nil || !retry {
		t.Fatalf("pushBatch retry=%v err=%v, want retry=true err=nil", retry, err)
	}
	if got := inner.maps[3].Status; got != "active" {
		t.Fatalf("map status %q after stale 403, want active (fence held, fresh gen not demoted)", got)
	}
	if len(e.codes) != 0 {
		t.Fatalf("exception codes = %v after stale 403, want none (only current gen raises)", e.codes)
	}
	if r := inner.find(1); r.State != "pending" {
		t.Fatalf("row state after stale 403 = %q, want pending (recoverable hold)", r.State)
	}
}

// fencedARIQueue wraps fakeARIQueue to simulate a reconnect that bumps
// reconnect_gen between ReleaseStale and MarkPropertyMapErrorForOutbox.
type fencedARIQueue struct {
	*fakeARIQueue
	bumpTo int64
}

func (q *fencedARIQueue) ReleaseStale(ctx context.Context, ids []int64) ([]int64, error) {
	released, err := q.fakeARIQueue.ReleaseStale(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, m := range q.fakeARIQueue.maps {
		m.ReconnectGen = q.bumpTo
	}
	return released, nil
}

func TestDrainBatchesNeverMixesKindsAndCompresses(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c,
		availRow(1, 1, "2026-12-10", "2026-12-10", 3),
		availRow(2, 1, "2026-12-11", "2026-12-11", 3),
		restrRow(3, 1, "2026-12-10"),
		availRow(4, 1, "2026-12-07", "2026-12-07", 5),
		availRow(5, 1, "2026-12-12", "2026-12-12", -2),
	)
	p := &fakePusher{}
	if err := newARIWorker(c, q, p, &fakeExc{}).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(p.avail) != 2 || len(p.restr) != 1 {
		t.Fatalf("calls avail=%d restr=%d, want 2 and 1", len(p.avail), len(p.restr))
	}
	if got := p.avail[0]; len(got) != 1 || got[0].DateFrom != "2026-12-10" || got[0].DateTo != "2026-12-11" || got[0].Availability != 3 {
		t.Fatalf("merged range wrong: %+v", got)
	}
	if got := p.avail[1]; len(got) != 1 || got[0].DateFrom != "2026-12-12" || got[0].Availability != 0 {
		t.Fatalf("past-strip or clamp wrong: %+v", got)
	}
	for _, r := range q.rows {
		if r.State != "synced" {
			t.Fatalf("row %d state %s, want synced", r.ID, r.State)
		}
	}
}

func TestDrainRetriesRateLimitedThenSyncs(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 1, "2026-12-10", "2026-12-10", 3))
	p := &fakePusher{errs: []error{ErrRateLimited}}
	w := newARIWorker(c, q, p, &fakeExc{})
	ctx := context.Background()
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if r := q.rows[0]; r.State != "pending" || r.Attempts != 1 {
		t.Fatalf("after 429: state %s attempts %d, want pending/1", r.State, r.Attempts)
	}
	if q.retries[0] != 30*time.Second {
		t.Fatalf("first backoff %v, want 30s", q.retries[0])
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if len(p.avail) != 1 {
		t.Fatal("row retried before its backoff elapsed")
	}
	c.now = c.now.Add(30 * time.Second)
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if q.rows[0].State != "synced" || len(p.avail) != 2 {
		t.Fatalf("after backoff: state %s pushes %d, want synced/2", q.rows[0].State, len(p.avail))
	}
}

func TestDrainBacksOffAndFailsAfterEightAttempts(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 1, "2026-12-10", "2026-12-10", 3))
	e := &fakeExc{}
	w := newARIWorker(c, q, &fakePusher{always: ErrUpstream}, e)
	for i := 0; i < 8; i++ {
		if err := w.Drain(context.Background()); err != nil {
			t.Fatal(err)
		}
		c.now = c.now.Add(time.Hour)
	}
	if r := q.rows[0]; r.State != "failed" || r.Attempts != 8 {
		t.Fatalf("state %s attempts %d, want failed/8", r.State, r.Attempts)
	}
	want := []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute,
		30 * time.Minute, 30 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	if len(q.retries) != len(want) {
		t.Fatalf("retries %v, want %v", q.retries, want)
	}
	for i := range want {
		if q.retries[i] != want[i] {
			t.Fatalf("retry %d delay %v, want %v", i, q.retries[i], want[i])
		}
	}
	if len(e.codes) != 1 || e.codes[0] != "pms_ari_failed" {
		t.Fatalf("exceptions %v, want [pms_ari_failed]", e.codes)
	}
}

func TestDrainSkipsLaterRowsOfBackingOffProperty(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c,
		availRow(1, 1, "2026-12-10", "2026-12-10", 3),
		restrRow(2, 1, "2026-12-10"),
		availRow(3, 2, "2026-12-10", "2026-12-10", 1),
	)
	p := &fakePusher{errs: []error{ErrRateLimited}}
	if err := newARIWorker(c, q, p, &fakeExc{}).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if q.find(2).State != "pending" || q.find(3).State != "synced" {
		t.Fatalf("row 2 state %s, row 3 state %s, want pending and synced", q.find(2).State, q.find(3).State)
	}
	if len(p.restr) != 0 {
		t.Fatal("restriction for property 1 was sent while its availability was backing off")
	}
}

func verifyingMap(apt int64, propertyID string) *PropertyMapRecord {
	return &PropertyMapRecord{ApartmentID: apt, OwnerUserID: 7, Provider: "channex",
		ExternalPropertyID: propertyID, ExternalRoomTypeID: "rt", ExternalRatePlanID: "rp", Status: "verifying"}
}

func TestEmptyCompressionDoesNotVerifyMap(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, ARIOutboxItem{ID: 1, OwnerUserID: 7, ApartmentID: 3, Kind: ariKindRestr, PayloadJSON: "[]", State: "pending"})
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	p := &fakePusher{}
	w := newARIWorker(c, q, p, &fakeExc{})
	if _, err := w.pushBatch(context.Background(), []ARIOutboxItem{*q.find(1)}, c.now); err != nil {
		t.Fatal(err)
	}
	if q.find(1).State != "synced" {
		t.Fatalf("empty row state %s, want synced", q.find(1).State)
	}
	if len(p.restr) != 0 {
		t.Fatal("empty compression reached the provider")
	}
	if got := q.maps[3].Status; got != "verifying" {
		t.Fatalf("map status %q after empty batch, want verifying", got)
	}
}

func TestRealPushVerifiesMap(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 3, "2026-12-10", "2026-12-10", 3))
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	p := &fakePusher{}
	if _, err := newARIWorker(c, q, p, &fakeExc{}).pushBatch(context.Background(), []ARIOutboxItem{*q.find(1)}, c.now); err != nil {
		t.Fatal(err)
	}
	if len(p.avail) != 1 {
		t.Fatalf("availability pushes %d, want 1", len(p.avail))
	}
	if got := q.maps[3].Status; got != "active" {
		t.Fatalf("map status %q after real push, want active", got)
	}
}

func TestReadSuccessWriteDeniedMarksMapError(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 3, "2026-12-20", "2026-12-21", 1))
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	p := &fakePusher{always: ErrForbidden}
	e := &fakeExc{}
	if err := newARIWorker(c, q, p, e).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(p.probes) != 1 {
		t.Fatalf("probes %v, want one read", p.probes)
	}
	if got := q.maps[3].Status; got != "error" {
		t.Fatalf("map status %q after read 200 and write 403, want error (never active)", got)
	}
	if len(e.codes) != 1 || e.codes[0] != "pms_channel_reconnect" {
		t.Fatalf("exception codes = %v, want [pms_channel_reconnect]", e.codes)
	}
}

func TestVerifyProbeSuccessKeepsMapVerifyingWithEmptyOutbox(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c)
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	p := &fakePusher{}
	if err := newARIWorker(c, q, p, &fakeExc{}).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := q.maps[3].Status; got != "verifying" {
		t.Fatalf("map status %q after read 200 with empty outbox, want verifying", got)
	}
	if len(p.probes) != 1 || p.probes[0] != "p3" {
		t.Fatalf("probes %v, want [p3]", p.probes)
	}
	if len(p.avail)+len(p.restr) != 0 {
		t.Fatal("verification probe sent ARI writes")
	}
}

func TestVerifyProbeForbiddenMarksErrorAndRaisesOnce(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c)
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	p := &fakePusher{probeErr: ErrForbidden}
	e := &fakeExc{}
	w := newARIWorker(c, q, p, e)
	for i := 0; i < 2; i++ {
		if err := w.Drain(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := q.maps[3].Status; got != "error" {
		t.Fatalf("map status %q after 403 probe, want error", got)
	}
	if len(e.codes) != 1 || e.codes[0] != "pms_channel_reconnect" {
		t.Fatalf("exceptions %v, want [pms_channel_reconnect]", e.codes)
	}
	if len(p.probes) != 1 {
		t.Fatalf("errored map probed %d times, want 1", len(p.probes))
	}
}

func TestVerifyProbeTransientErrorKeepsVerifying(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c)
	q.maps = map[int64]*PropertyMapRecord{3: verifyingMap(3, "p3")}
	e := &fakeExc{}
	if err := newARIWorker(c, q, &fakePusher{probeErr: ErrUpstream}, e).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := q.maps[3].Status; got != "verifying" {
		t.Fatalf("map status %q after 5xx probe, want verifying", got)
	}
	if len(e.codes) != 0 {
		t.Fatalf("exceptions %v after transient probe error, want none", e.codes)
	}
}

func TestVerifyProbeLeavesActiveMapsAlone(t *testing.T) {
	c := &fakeClock{now: ariT0}
	q := newFakeQueue(c, availRow(1, 4, "2026-12-10", "2026-12-10", 2))
	q.maps = map[int64]*PropertyMapRecord{
		3: verifyingMap(3, "p3"),
		4: {ApartmentID: 4, OwnerUserID: 7, Provider: "channex", ExternalPropertyID: "p4", Status: "active"},
	}
	p := &fakePusher{probeErr: ErrUpstream}
	if err := newARIWorker(c, q, p, &fakeExc{}).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if q.find(1).State != "synced" || len(p.avail) != 1 {
		t.Fatalf("active apartment row state %s pushes %d, want synced/1", q.find(1).State, len(p.avail))
	}
	if len(p.probes) != 1 || p.probes[0] != "p3" {
		t.Fatalf("probes %v, want only [p3]", p.probes)
	}
	if got := q.maps[3].Status; got != "verifying" {
		t.Fatalf("verifying map status %q, want verifying", got)
	}
}
