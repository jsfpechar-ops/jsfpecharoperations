package pms

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeBook struct {
	ev         []string
	acked      map[string]bool
	props      map[string]PropertyRef
	bookings   map[string]bool
	failUpsert map[string]bool
	pages      [][]BookingRevision
	feedFn     func() []BookingRevision
	feedCalls  int
	inputs     []BookingInput
	excCodes   []string
	recovered  []BookingRevision
	since      string
}

func newBookFake() *fakeBook {
	return &fakeBook{acked: map[string]bool{}, bookings: map[string]bool{}, failUpsert: map[string]bool{},
		props: map[string]PropertyRef{"p1": {OwnerUserID: 7, ApartmentID: 3}}}
}

func (f *fakeBook) ListBookingRevisionsFeed(_ context.Context, _ string) ([]BookingRevision, error) {
	f.feedCalls++
	if f.feedFn != nil {
		return f.feedFn(), nil
	}
	if len(f.pages) == 0 {
		return nil, nil
	}
	p := f.pages[0]
	f.pages = f.pages[1:]
	return p, nil
}

func (f *fakeBook) AckBookingRevision(_ context.Context, id string) error {
	f.ev = append(f.ev, "ack:"+id)
	return nil
}

func (f *fakeBook) ListBookingsSince(_ context.Context, since string) ([]BookingRevision, error) {
	f.since = since
	return f.recovered, nil
}

func (f *fakeBook) ResolveProperty(_ context.Context, _, ext string) (PropertyRef, bool, error) {
	ref, ok := f.props[ext]
	return ref, ok, nil
}

func (f *fakeBook) IsAcked(_ context.Context, _ int64, id string) (bool, error) {
	return f.acked[id], nil
}

func (f *fakeBook) FindBooking(_ context.Context, _ int64, _, bid string) (ExistingBooking, error) {
	filed, ok := f.bookings[bid]
	return ExistingBooking{Found: ok, AlreadyFiledSent: filed}, nil
}

func (f *fakeBook) UpsertFromRevision(_ context.Context, in BookingInput) error {
	if f.failUpsert[in.Revision.ID] {
		return errors.New("db unavailable")
	}
	f.inputs = append(f.inputs, in)
	f.ev = append(f.ev, "upsert:"+in.Revision.ID)
	return nil
}

func (f *fakeBook) MarkAcked(_ context.Context, _ int64, id string, _ time.Time) error {
	f.ev = append(f.ev, "mark:"+id)
	return nil
}

func (f *fakeBook) RaiseException(_ context.Context, _ int64, code, _, _ string) error {
	f.excCodes = append(f.excCodes, code)
	return nil
}

func newIngest(f *fakeBook) *BookingIngestor {
	return &BookingIngestor{Provider: f, Resolver: f, Writer: f, Exceptions: f,
		ProviderName: "channex", Now: func() time.Time { return ariT0 }}
}

func revFor(id, status, country string) BookingRevision {
	return BookingRevision{ID: id, PropertyID: "p1", BookingID: "b-" + id, Status: status,
		Customer: GuestContact{Mail: "guest@example.test", Country: country}}
}

func mkPage(prefix string, n int) []BookingRevision {
	out := make([]BookingRevision, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, revFor(fmt.Sprintf("%s%d", prefix, i), "new", "CZ"))
	}
	return out
}

func sameEvents(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestUpsertFailureNeverAcks(t *testing.T) {
	f := newBookFake()
	f.failUpsert["r1"] = true
	if err := newIngest(f).ProcessRevision(context.Background(), revFor("r1", "new", "CZ")); err == nil {
		t.Fatal("want error when persistence fails")
	}
	if !sameEvents(f.ev) {
		t.Fatalf("events %v, want none: ack must never run after a failed write", f.ev)
	}
}

func TestAckOnlyAfterPersist(t *testing.T) {
	f := newBookFake()
	if err := newIngest(f).ProcessRevision(context.Background(), revFor("r1", "new", "CZ")); err != nil {
		t.Fatal(err)
	}
	if !sameEvents(f.ev, "upsert:r1", "ack:r1", "mark:r1") {
		t.Fatalf("events %v, want upsert before ack", f.ev)
	}
}

func TestAlreadyAckedIsNoOp(t *testing.T) {
	f := newBookFake()
	f.acked["r1"] = true
	if err := newIngest(f).ProcessRevision(context.Background(), revFor("r1", "new", "CZ")); err != nil {
		t.Fatal(err)
	}
	if len(f.ev) != 0 {
		t.Fatalf("events %v, want none", f.ev)
	}
}

func TestMaskedContactSavesAcksAndRaises(t *testing.T) {
	f := newBookFake()
	rev := revFor("r1", "new", "CZ")
	rev.Customer.Mail = "***"
	if err := newIngest(f).ProcessRevision(context.Background(), rev); err != nil {
		t.Fatal(err)
	}
	if !sameEvents(f.ev, "upsert:r1", "ack:r1", "mark:r1") {
		t.Fatalf("events %v, want saved then acked", f.ev)
	}
	if len(f.excCodes) != 1 || f.excCodes[0] != "pms_contact_masked" {
		t.Fatalf("codes %v, want pms_contact_masked", f.excCodes)
	}
}

func TestRecoverBookingsSinceNeverAcks(t *testing.T) {
	f := newBookFake()
	f.recovered = []BookingRevision{revFor("b1", "new", "DE")}
	if err := newIngest(f).RecoverBookingsSince(context.Background(), "2026-12-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if !sameEvents(f.ev, "upsert:b1") || f.since != "2026-12-01T00:00:00Z" {
		t.Fatalf("events %v since %q, want upsert only", f.ev, f.since)
	}
}

func TestFiledStayChangeIsRecordedAndAcked(t *testing.T) {
	f := newBookFake()
	f.bookings["b-r1"] = true
	if err := newIngest(f).ProcessRevision(context.Background(), revFor("r1", "cancelled", "CZ")); err != nil {
		t.Fatal(err)
	}
	if !sameEvents(f.ev, "upsert:r1", "ack:r1", "mark:r1") {
		t.Fatalf("events %v, want recorded then acked", f.ev)
	}
	in := f.inputs[0]
	if !in.FiledConflict || len(in.Exceptions) != 1 || in.Exceptions[0].Code != "pms_filed_stay_changed" ||
		in.Exceptions[0].Severity != "critical" {
		t.Fatalf("input %+v, want FiledConflict with critical pms_filed_stay_changed", in)
	}
}

func TestForeignGuestFlaggedWithoutException(t *testing.T) {
	f := newBookFake()
	ing := newIngest(f)
	for _, r := range []BookingRevision{revFor("r1", "new", "DE"), revFor("r2", "new", "cz"), revFor("r3", "new", "***")} {
		if err := ing.ProcessRevision(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if !f.inputs[0].ForeignGuest || len(f.inputs[0].Exceptions) != 0 || len(f.excCodes) != 1 || f.excCodes[0] != "pms_contact_masked" {
		t.Fatalf("DE input %+v codes %v, want ForeignGuest, and only the masked row raising pms_contact_masked", f.inputs[0], f.excCodes)
	}
	if f.inputs[1].ForeignGuest || f.inputs[2].ForeignGuest {
		t.Fatalf("CZ or masked input flagged as foreign: %+v %+v", f.inputs[1], f.inputs[2])
	}
}

func TestUnmappedPropertyPreservedAndNotAckedByDefault(t *testing.T) {
	f := newBookFake()
	rev := revFor("r1", "new", "CZ")
	rev.PropertyID = "zzz"
	ing := newIngest(f)
	err := ing.ProcessRevision(context.Background(), rev)
	if !errors.Is(err, ErrUnmappedProperty) {
		t.Fatalf("got err=%v, want ErrUnmappedProperty", err)
	}
	if len(f.ev) != 0 {
		t.Fatalf("events %v, want NO ack on unmapped property by default", f.ev)
	}
	// Explicit opt-in still allows skipping stray test properties.
	ing.AllowSkipUnmapped = true
	if err := ing.ProcessRevision(context.Background(), rev); err != nil {
		t.Fatal(err)
	}
	if !sameEvents(f.ev, "ack:r1") {
		t.Fatalf("events %v, want ack when AllowSkipUnmapped=true", f.ev)
	}
}

func TestFeedKeepsDrainingPastBadRevision(t *testing.T) {
	f := newBookFake()
	f.failUpsert["r5"] = true
	f.pages = [][]BookingRevision{mkPage("r", feedPageLimit), mkPage("s", 3)}
	acked, failed, err := newIngest(f).PollUnackedFeed(context.Background())
	if err != nil || acked != feedPageLimit-1+3 || failed != 1 || f.feedCalls != 2 {
		t.Fatalf("acked %d failed %d err %v calls %d, want %d/1/nil/2", acked, failed, err, f.feedCalls, feedPageLimit+2)
	}
}

func TestFeedDrainCapsAtFiftyPages(t *testing.T) {
	f := newBookFake()
	n := 0
	f.feedFn = func() []BookingRevision {
		n++
		return mkPage(fmt.Sprintf("p%d_", n), feedPageLimit)
	}
	acked, _, err := newIngest(f).PollUnackedFeed(context.Background())
	if err != nil || f.feedCalls != feedMaxPages || acked != feedMaxPages*feedPageLimit {
		t.Fatalf("calls %d acked %d err %v, want %d pages", f.feedCalls, acked, err, feedMaxPages)
	}
}
