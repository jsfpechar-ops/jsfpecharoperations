package channex

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func boolPtr(b bool) *bool { return &b }

func TestPushAvailabilityPayload(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	err := c.PushAvailability(bg, []pms.AvailabilityUpdate{{PropertyID: "p-1", RoomTypeID: "rt-1", DateFrom: "2027-03-10", DateTo: "2027-03-10", Availability: 2}})
	expect(t, err == nil, "push: %v", err)
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/availability", "request %s %s", got.method, got.uri)
	want := `{"values":[{"property_id":"p-1","room_type_id":"rt-1","date_from":"2027-03-10","date_to":"2027-03-10","availability":2}]}`
	expect(t, got.body == want, "body = %s", got.body)
}

func TestPushEmptyUpdatesIsNoop(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	expect(t, c.PushAvailability(bg, nil) == nil && c.PushRestrictions(bg, nil) == nil, "empty push failed")
	expect(t, len(ch) == 0, "empty push sent %d requests", len(ch))
}

func TestPushRestrictionsRateOnlyOmitsOtherFields(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	rate := int64(9500)
	err := c.PushRestrictions(bg, []pms.RestrictionUpdate{{PropertyID: "p-1", RatePlanID: "rp-1", DateFrom: "2027-03-10", DateTo: "2027-03-10", Rate: &rate}})
	expect(t, err == nil, "push: %v", err)
	body := (<-ch).body
	expect(t, strings.Contains(body, `"rate":9500`), "rate missing: %s", body)
	for _, field := range []string{"min_stay_arrival", "max_stay", "closed_to_arrival", "stop_sell"} {
		expect(t, !strings.Contains(body, field), "untouched %s sent: %s", field, body)
	}
}

func TestGetRestrictionsRequiresFilter(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":[]}`)
	_, err := c.GetRestrictions(bg, "p-1", "2027-03-10", "2027-03-10", nil)
	expect(t, err != nil && len(ch) == 0, "GET without filter must fail before any request")
}

func TestGetAvailabilityAndRestrictionsParseRows(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":[{"id":"a1","type":"availability","attributes":{"property_id":"p-1","room_type_id":"rt-1","date":"2027-03-10","availability":3}}]}`)
	rows, err := c.GetAvailability(bg, "p-1", "2027-03-10", "2027-03-11")
	expect(t, err == nil && len(rows) == 1, "rows %v err %v", rows, err)
	expect(t, rows[0].RoomTypeID == "rt-1" && rows[0].DateFrom == "2027-03-10" && rows[0].DateTo == "2027-03-10" && rows[0].Availability == 3, "row %+v", rows[0])
	u, _ := url.ParseRequestURI((<-ch).uri)
	expect(t, u.Query().Get("filter[date][lte]") == "2027-03-11", "query %s", u.RawQuery)

	c2, ch2 := recordingClient(t, http.StatusOK, `{"data":[{"id":"r1","type":"restriction","attributes":{"property_id":"p-1","rate_plan_id":"rp-1","date":"2027-03-10","rate":9500,"stop_sell":true}}]}`)
	rs, err := c2.GetRestrictions(bg, "p-1", "2027-03-10", "2027-03-10", []string{"rate", "stop_sell"})
	expect(t, err == nil && len(rs) == 1, "restrictions %v err %v", rs, err)
	expect(t, rs[0].Rate != nil && *rs[0].Rate == 9500 && rs[0].StopSell != nil && *rs[0].StopSell && rs[0].MinStayArrival == nil, "restriction %+v", rs[0])
	u2, _ := url.ParseRequestURI((<-ch2).uri)
	expect(t, u2.Query().Get("filter[restrictions]") == "rate,stop_sell", "filter %s", u2.RawQuery)
}

func TestCompressAvailabilityMergesAndFiltersPast(t *testing.T) {
	in := []pms.AvailabilityUpdate{
		{RoomTypeID: "rt-1", DateFrom: "2026-12-01", DateTo: "2026-12-01", Availability: 3},
		{RoomTypeID: "rt-1", DateFrom: "2027-03-10", DateTo: "2027-03-10", Availability: 3},
		{RoomTypeID: "rt-1", DateFrom: "2027-03-11", DateTo: "2027-03-11", Availability: 3},
		{RoomTypeID: "rt-1", DateFrom: "2027-03-12", DateTo: "2027-03-12", Availability: 3},
		{RoomTypeID: "rt-1", DateFrom: "2027-03-13", DateTo: "2027-03-13", Availability: 5},
	}
	out := pms.CompressAvailability(in, "2026-12-08")
	expect(t, len(out) == 2, "runs = %+v", out)
	expect(t, out[0].DateFrom == "2027-03-10" && out[0].DateTo == "2027-03-12" && out[0].Availability == 3, "run0 %+v", out[0])
	expect(t, out[1].DateFrom == "2027-03-13" && out[1].DateTo == "2027-03-13" && out[1].Availability == 5, "run1 %+v", out[1])
}

func TestCompressRestrictionsKeepsOmittedFieldsNil(t *testing.T) {
	rate, other := int64(9500), int64(8000)
	in := []pms.RestrictionUpdate{
		{RatePlanID: "rp-1", DateFrom: "2027-03-10", DateTo: "2027-03-10", Rate: &rate},
		{RatePlanID: "rp-1", DateFrom: "2027-03-11", DateTo: "2027-03-11", Rate: &rate},
		{RatePlanID: "rp-1", DateFrom: "2027-03-12", DateTo: "2027-03-12", Rate: &other},
	}
	out := pms.CompressRestrictions(in, "")
	expect(t, len(out) == 2, "runs = %d", len(out))
	expect(t, out[0].DateTo == "2027-03-11" && out[0].Rate != nil && *out[0].Rate == 9500, "run0 %+v", out[0])
	expect(t, out[0].StopSell == nil && out[0].MinStayArrival == nil && out[0].ClosedToArrival == nil, "omitted fields became non-nil")
}

func TestBookingRevisionUnmaskedParse(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, readFixture(t, "booking_revision.json"))
	b, err := c.GetBookingRevision(bg, "rev-1")
	expect(t, err == nil, "get: %v", err)
	expect(t, (<-ch).uri == "/api/v1/booking_revisions/rev-1", "booking uri")
	expect(t, b.ID == "5f1c2a00-0000-4000-8000-000000000001" && b.BookingID == "bk-syn-001", "ids %q %q", b.ID, b.BookingID)
	expect(t, len(b.Rooms) == 2 && b.Rooms[1].IsCancelled, "rooms %+v", b.Rooms)
	expect(t, b.Rooms[0].Days["2026-12-09"] == "95.00" && b.Rooms[0].Days["2026-12-10"] == "95.00", "days %v", b.Rooms[0].Days)
	expect(t, !b.Customer.HasMaskedContact() && b.Customer.Mail == "test.guest@example.com", "unmasked contact expected")
}

func TestBookingRevisionMaskedDetected(t *testing.T) {
	masked := strings.Replace(readFixture(t, "booking_revision.json"), "test.guest@example.com", "***", 1)
	c, _ := recordingClient(t, http.StatusOK, masked)
	b, err := c.GetBookingRevision(bg, "rev-1")
	expect(t, err == nil && b.Customer.HasMaskedContact(), "masked mail not detected: %v", err)
}

func TestMaskedContactTable(t *testing.T) {
	cases := []struct {
		name string
		g    pms.GuestContact
		want bool
	}{
		{"empty", pms.GuestContact{}, false},
		{"mail", pms.GuestContact{Mail: "***"}, true},
		{"phone", pms.GuestContact{Phone: "+1 ***"}, true},
		{"country", pms.GuestContact{Country: "***"}, true},
		{"address", pms.GuestContact{Address: "1 *** Street"}, true},
		{"name and city only", pms.GuestContact{Name: "***", City: "***"}, false},
	}
	for _, tc := range cases {
		expect(t, tc.g.HasMaskedContact() == tc.want, "%s: HasMaskedContact = %v, want %v", tc.name, !tc.want, tc.want)
	}
}

func TestAckBookingRevisionPath(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	expect(t, c.AckBookingRevision(bg, "rev-1") == nil, "ack failed")
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/booking_revisions/rev-1/ack", "%s %s", got.method, got.uri)
}

func TestBookingFeedQueryAndDays(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":[{"id":"rev-9","type":"booking_revision","attributes":{"booking_id":"bk-9","rooms":[{"days":{"2026-12-09":"95.00"}}]}}]}`)
	revs, err := c.ListBookingRevisionsFeed(bg, "p-1")
	expect(t, err == nil && len(revs) == 1, "feed %v err %v", revs, err)
	expect(t, revs[0].ID == "rev-9" && revs[0].BookingID == "bk-9" && revs[0].Rooms[0].Days["2026-12-09"] == "95.00", "feed row %+v", revs[0])
	u, _ := url.ParseRequestURI((<-ch).uri)
	expect(t, u.Path == "/api/v1/booking_revisions/feed" && u.Query().Get("filter[property_id]") == "p-1", "feed uri %s", u.RawQuery)
}
