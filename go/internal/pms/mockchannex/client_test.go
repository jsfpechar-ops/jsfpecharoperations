package mockchannex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

var testNow = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func seededClient(t *testing.T) *Client {
	t.Helper()
	c := New(func() time.Time { return testNow })
	c.SeedProperty("prop-1", "rt-1", "rp-1", testNow)
	return c
}

func TestARIPushAndReadBack(t *testing.T) {
	c := New(nil)
	ctx := context.Background()
	price := int64(300000)
	if err := c.PushRestrictions(ctx, []pms.RestrictionUpdate{{
		PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-01-05", DateTo: "2027-01-07", Rate: &price,
	}}); err != nil {
		t.Fatalf("push restrictions: %v", err)
	}
	if err := c.PushAvailability(ctx, []pms.AvailabilityUpdate{{
		PropertyID: "p", RoomTypeID: "rt", DateFrom: "2027-01-05", DateTo: "2027-01-06", Availability: 0,
	}}); err != nil {
		t.Fatalf("push availability: %v", err)
	}

	rs, err := c.GetRestrictions(ctx, "p", "2027-01-01", "2027-01-31", nil)
	if err != nil || len(rs) != 3 {
		t.Fatalf("restrictions: len=%d err=%v, want 3 nights", len(rs), err)
	}
	if rs[0].Rate == nil || *rs[0].Rate != price {
		t.Fatalf("rate not stored for first night: %+v", rs[0])
	}

	av, err := c.GetAvailability(ctx, "p", "2027-01-05", "2027-01-31")
	if err != nil || len(av) != 2 || av[0].Availability != 0 {
		t.Fatalf("availability: %+v err=%v", av, err)
	}
}

func TestARIPartialRestrictionKeepsOtherFields(t *testing.T) {
	c := New(nil)
	ctx := context.Background()
	rate := int64(250000)
	minStay := 2
	_ = c.PushRestrictions(ctx, []pms.RestrictionUpdate{{PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-02-01", DateTo: "2027-02-01", Rate: &rate, MinStayArrival: &minStay}})
	stop := true
	_ = c.PushRestrictions(ctx, []pms.RestrictionUpdate{{PropertyID: "p", RatePlanID: "rp", DateFrom: "2027-02-01", DateTo: "2027-02-01", StopSell: &stop}})

	rs, _ := c.GetRestrictions(ctx, "p", "2027-02-01", "2027-02-01", nil)
	if len(rs) != 1 || rs[0].Rate == nil || *rs[0].Rate != rate || rs[0].StopSell == nil || !*rs[0].StopSell {
		t.Fatalf("partial merge lost fields: %+v", rs)
	}
}

func TestARIRejectsOversizedAndInvertedRanges(t *testing.T) {
	c := New(nil)
	ctx := context.Background()
	if err := c.PushAvailability(ctx, []pms.AvailabilityUpdate{{PropertyID: "p", RoomTypeID: "rt", DateFrom: "2027-03-02", DateTo: "2027-03-01"}}); err == nil {
		t.Fatal("inverted range accepted")
	}
	if err := c.PushAvailability(ctx, []pms.AvailabilityUpdate{{PropertyID: "p", RoomTypeID: "rt", DateFrom: "2027-01-01", DateTo: "2028-06-01"}}); err == nil {
		t.Fatal("range beyond limit accepted")
	}
}

func TestSeedCreatesSixtyNightsOfRates(t *testing.T) {
	c := seededClient(t)
	rs, _ := c.GetRestrictions(context.Background(), "prop-1", "2026-12-11", "2027-02-08", nil)
	if len(rs) != 60 {
		t.Fatalf("seeded nights = %d, want 60", len(rs))
	}
	var sawWeekend bool
	for _, r := range rs {
		if r.Rate == nil {
			t.Fatalf("night %s has no rate", r.DateFrom)
		}
		if *r.Rate == weekendMinor {
			sawWeekend = true
		}
	}
	if !sawWeekend {
		t.Fatal("expected weekend pricing in the seeded window")
	}
}

func TestSeedIsIdempotent(t *testing.T) {
	c := seededClient(t)
	ctx := context.Background()
	c.SeedProperty("prop-1", "rt-1", "rp-1", testNow.Add(48*time.Hour))
	threads, _ := c.ListMessageThreads(ctx, "prop-1")
	revs, _ := c.ListBookingRevisionsFeed(ctx, "prop-1")
	reviews, _ := c.ListReviews(ctx, "prop-1")
	if len(threads) != 2 || len(revs) != 3 || len(reviews) != 1 {
		t.Fatalf("threads=%d revs=%d reviews=%d, want 2/3/1", len(threads), len(revs), len(reviews))
	}
}

func TestReservationsFeedAndAck(t *testing.T) {
	c := seededClient(t)
	ctx := context.Background()
	pending, _ := c.ListBookingsSince(ctx, "")
	if len(pending) != 3 {
		t.Fatalf("pending revisions = %d, want 3", len(pending))
	}
	if err := c.AckBookingRevision(ctx, pending[0].ID); err != nil {
		t.Fatalf("ack: %v", err)
	}
	pending, _ = c.ListBookingsSince(ctx, "")
	if len(pending) != 2 {
		t.Fatalf("pending after ack = %d, want 2", len(pending))
	}
	rev, err := c.GetBookingRevision(ctx, "mock-rev-prop-1-2")
	if err != nil || rev.BookingID != "mock-bk-prop-1-2" || rev.Currency != "CZK" {
		t.Fatalf("get revision: %+v err=%v", rev, err)
	}
	if _, err := c.GetBookingRevision(ctx, "missing"); err == nil {
		t.Fatal("missing revision returned no error")
	}
}

func TestMessagesRoundTripAndInjection(t *testing.T) {
	c := seededClient(t)
	ctx := context.Background()
	threads, _ := c.ListMessageThreads(ctx, "prop-1")
	first := threads[0].ID
	msgs, _ := c.ListThreadMessages(ctx, first)
	if len(msgs) != 1 || msgs[0].Sender != "guest" || !strings.Contains(msgs[0].Body, "Wi-Fi") {
		t.Fatalf("seed message: %+v", msgs)
	}

	if _, err := c.InjectGuestMessage(first, "Můžeme přijet dřív?"); err != nil {
		t.Fatalf("inject: %v", err)
	}
	if err := c.SendThreadMessage(ctx, first, "Ano, od 12:00 v pořádku."); err != nil {
		t.Fatalf("send: %v", err)
	}
	msgs, _ = c.ListThreadMessages(ctx, first)
	if len(msgs) != 3 || msgs[1].Sender != "guest" || msgs[2].Sender != "host" {
		t.Fatalf("thread after inject+reply: %+v", msgs)
	}

	if _, err := c.InjectGuestMessage("nope", "x"); err == nil {
		t.Fatal("inject into unknown thread returned no error")
	}
	if err := c.SendThreadMessage(ctx, "nope", "x"); err == nil {
		t.Fatal("send to unknown thread returned no error")
	}
}

func TestSendBookingMessageUsesBookingThread(t *testing.T) {
	c := seededClient(t)
	id, err := c.SendBookingMessageWithID(context.Background(), "mock-bk-prop-1-2", "Vítejte")
	if err != nil || id == "" {
		t.Fatalf("send booking message: id=%q err=%v", id, err)
	}
	if _, err := c.SendBookingMessageWithID(context.Background(), "unknown", "x"); err == nil {
		t.Fatal("unknown booking returned no error")
	}
}

func TestReviewReplyMarksReplied(t *testing.T) {
	c := seededClient(t)
	ctx := context.Background()
	reviews, _ := c.ListReviews(ctx, "prop-1")
	if reviews[0].IsReplied {
		t.Fatal("seeded review should start unreplied")
	}
	if err := c.ReplyReview(ctx, reviews[0].ID, "Děkujeme za hodnocení."); err != nil {
		t.Fatalf("reply: %v", err)
	}
	reviews, _ = c.ListReviews(ctx, "prop-1")
	if !reviews[0].IsReplied || reviews[0].Reply == "" {
		t.Fatalf("reply not stored: %+v", reviews[0])
	}
	if err := c.ReplyReview(ctx, "missing", "x"); err == nil {
		t.Fatal("reply to unknown review returned no error")
	}
}

func TestProvisioningIDsAndInstall(t *testing.T) {
	c := New(nil)
	ctx := context.Background()
	p, _ := c.CreateProperty(ctx, pms.Property{Title: "Byt 1"})
	rt, _ := c.CreateRoomType(ctx, pms.RoomType{PropertyID: p.ID, Title: "Byt"})
	rp, _ := c.CreateRatePlan(ctx, pms.RatePlan{PropertyID: p.ID, RoomTypeID: rt.ID, Title: "Flexibilní"})
	if p.ID == "" || rt.ID == "" || rp.ID == "" || p.ID == rt.ID {
		t.Fatalf("ids not unique: %q %q %q", p.ID, rt.ID, rp.ID)
	}
	if err := c.InstallApplication(ctx, p.ID, "channex_messages"); err != nil || !c.Installed(p.ID, "channex_messages") {
		t.Fatalf("install not recorded: err=%v", err)
	}
	tok, err := c.CreateOneTimeToken(ctx, p.ID, "", "host")
	if err != nil || tok.Token == "" {
		t.Fatalf("token: %+v err=%v", tok, err)
	}
	plans, _ := c.ListRatePlans(ctx, p.ID)
	if len(plans) != 1 || plans[0].ID != rp.ID {
		t.Fatalf("rate plans: %+v", plans)
	}
}

func TestFrameHandlerIsStaticAndLocal(t *testing.T) {
	rec := httptest.NewRecorder()
	FrameHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, FrameBase+"/auth/exchange?oauth_session_key=x", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"CHANNEX MOCK", "Airbnb", "Booking.com", "Vrbo"} {
		if !strings.Contains(body, want) {
			t.Fatalf("frame missing %q", want)
		}
	}
	if strings.Contains(body, "oauth_session_key") || strings.Contains(body, "https://") {
		t.Fatal("frame must not echo the token or reference an external origin")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatal("frame missing CSP frame-ancestors")
	}
	if strings.Contains(rec.Header().Get("Set-Cookie"), "=") {
		t.Fatal("frame must not set cookies")
	}
}

func TestFrameHandlerRejectsWrites(t *testing.T) {
	rec := httptest.NewRecorder()
	FrameHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, FrameBase+"/auth/exchange", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d, want 405", rec.Code)
	}
}
