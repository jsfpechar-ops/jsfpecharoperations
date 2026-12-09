package channex

import (
	"fmt"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestHealthFromPropertyMap(t *testing.T) {
	cases := []struct {
		name   string
		pm     pms.PropertyMapRecord
		mapped bool
		want   ConnectionHealth
	}{
		{"unmapped", pms.PropertyMapRecord{Status: ConnectionError}, false, ConnectionHealth{}},
		{"active with chat", pms.PropertyMapRecord{Status: "active", ChatEnabled: true}, true,
			ConnectionHealth{Mapped: true, ChatEnabled: true}},
		{"pending without chat", pms.PropertyMapRecord{Status: "pending"}, true,
			ConnectionHealth{Mapped: true}},
		{"error needs reconnect", pms.PropertyMapRecord{Status: ConnectionError, ChatEnabled: true}, true,
			ConnectionHealth{Mapped: true, ChatEnabled: true, NeedsReconnect: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HealthFromPropertyMap(tc.pm, tc.mapped); got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestApplyProviderError(t *testing.T) {
	at := time.Date(2026, 12, 9, 22, 0, 0, 0, time.UTC)
	forbidden := fmt.Errorf("channex: %w", pms.ErrForbidden)
	cases := []struct {
		name    string
		status  string
		err     error
		changed bool
	}{
		{"active forbidden", "active", forbidden, true},
		{"pending forbidden", "pending", forbidden, true},
		{"already error", ConnectionError, forbidden, false},
		{"rate limited keeps status", "active", pms.ErrRateLimited, false},
		{"upstream keeps status", "active", pms.ErrUpstream, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pm, changed := ApplyProviderError(pms.PropertyMapRecord{Status: tc.status}, tc.err, at)
			if changed != tc.changed {
				t.Fatalf("changed=%v want %v", changed, tc.changed)
			}
			if changed && pm.Status != ConnectionError {
				t.Fatalf("status=%q want %q", pm.Status, ConnectionError)
			}
			if !changed && pm.Status != tc.status {
				t.Fatalf("unchanged record status=%q want %q", pm.Status, tc.status)
			}
		})
	}
}

func TestPlanAutoImport(t *testing.T) {
	rates := []pms.RatePlan{
		{ID: "rp1", PropertyID: "p1", RoomTypeID: "rt1"},
		{ID: "rp2", PropertyID: "p1", RoomTypeID: "rt1"},
		{ID: "rp1", PropertyID: "p1", RoomTypeID: "rt1"},
		{ID: "rp3", PropertyID: "p2", RoomTypeID: "rt9"},
		{ID: "", PropertyID: "p1", RoomTypeID: "rt2"},
	}
	plan := PlanAutoImport("p1", rates)
	if plan.PropertyID != "p1" || len(plan.RatePlanIDs) != 2 || plan.RatePlanIDs[0] != "rp1" || plan.RatePlanIDs[1] != "rp2" {
		t.Fatalf("rate plans: %+v", plan)
	}
	if len(plan.RoomTypeIDs) != 1 || plan.RoomTypeIDs[0] != "rt1" {
		t.Fatalf("room types: %+v", plan.RoomTypeIDs)
	}
}
