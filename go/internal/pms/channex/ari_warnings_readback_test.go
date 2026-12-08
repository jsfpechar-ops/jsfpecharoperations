package channex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestCompressClipsRangeSpanningMidnightInsteadOfDropping(t *testing.T) {
	got := pms.CompressAvailability([]pms.AvailabilityUpdate{
		{PropertyID: "p1", RoomTypeID: "rt1", DateFrom: "2026-12-07", DateTo: "2026-12-10", Availability: 1},
		{PropertyID: "p1", RoomTypeID: "rt1", DateFrom: "2026-12-05", DateTo: "2026-12-07", Availability: 0},
	}, "2026-12-08")
	if len(got) != 1 || got[0].DateFrom != "2026-12-08" || got[0].DateTo != "2026-12-10" {
		t.Fatalf("got %+v, want single clipped range 2026-12-08..2026-12-10", got)
	}
}

func TestPushARIRejectsHTTP200WithMetaWarnings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"meta":{"message":"Success","warnings":[{"date":"2026-12-09","message":"invalid room_type_id"}]}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", MaxRetries: -1}
	if err := c.PushAvailability(context.Background(), []pms.AvailabilityUpdate{{PropertyID: "p1", RoomTypeID: "rt1", DateFrom: "2026-12-09", DateTo: "2026-12-09", Availability: 1}}); !errors.Is(err, pms.ErrUpstream) {
		t.Fatalf("PushAvailability with warnings: got err=%v, want ErrUpstream", err)
	}
	rate := int64(24000)
	if err := c.PushRestrictions(context.Background(), []pms.RestrictionUpdate{{PropertyID: "p1", RatePlanID: "rp1", DateFrom: "2026-12-09", DateTo: "2026-12-09", Rate: &rate}}); !errors.Is(err, pms.ErrUpstream) {
		t.Fatalf("PushRestrictions with warnings: got err=%v, want ErrUpstream", err)
	}
}

func TestGetAvailabilityAndRestrictionsDecodeLiveChannexMapShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/availability" {
			_, _ = w.Write([]byte(`{"data":{"rt-1":{"2026-12-09":1,"2026-12-10":0}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"rp-1":{"2026-12-09":{"rate":"240.50","min_stay_arrival":2,"stop_sell":false}}}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", MaxRetries: -1}
	av, err := c.GetAvailability(context.Background(), "p1", "2026-12-09", "2026-12-10")
	if err != nil || len(av) != 2 || av[0].Availability != 1 || av[1].Availability != 0 || av[0].RoomTypeID != "rt-1" {
		t.Fatalf("GetAvailability map decode: %+v, err=%v", av, err)
	}
	rs, err := c.GetRestrictions(context.Background(), "p1", "2026-12-09", "2026-12-09", []string{"rate", "min_stay_arrival", "stop_sell"})
	if err != nil || len(rs) != 1 || rs[0].Rate == nil || *rs[0].Rate != 24050 || rs[0].MinStayArrival == nil || *rs[0].MinStayArrival != 2 {
		t.Fatalf("GetRestrictions map decode: %+v, err=%v", rs, err)
	}
}
