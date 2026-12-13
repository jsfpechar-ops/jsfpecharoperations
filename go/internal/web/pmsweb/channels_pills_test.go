package pmsweb

import (
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
)

var channelsPillNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func TestChannelsPillStateWindows(t *testing.T) {
	cases := []struct {
		name   string
		status string
		last   time.Time
		window time.Duration
		want   string
	}{
		{"paused map shows paused", "paused", channelsPillNow.Add(-time.Hour), channelsBookingsWindow, channelsStatePaused},
		{"pending map waits for first sync", "pending", time.Time{}, channelsBookingsWindow, channelsStateWaiting},
		{"active without evidence waits", "active", time.Time{}, channelsBookingsWindow, channelsStateWaiting},
		{"active with fresh evidence is working", "active", channelsPillNow.Add(-2 * time.Hour), channelsBookingsWindow, channelsStateOK},
		{"active with old evidence is stale", "active", channelsPillNow.Add(-30 * time.Hour), channelsBookingsWindow, channelsStateStale},
		{"prices use the 12 hour window", "active", channelsPillNow.Add(-13 * time.Hour), channelsPricesWindow, channelsStateStale},
		{"bookings still fresh at 13 hours", "active", channelsPillNow.Add(-13 * time.Hour), channelsBookingsWindow, channelsStateOK},
		{"failed credentials need reconnect", channex.ConnectionError, channelsPillNow, channelsPricesWindow, channelsStateReconnect},
		{"reconnect awaiting verification", channex.ConnectionVerifying, channelsPillNow, channelsPricesWindow, channelsStateVerifying},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := channelsPillState(tc.status, tc.last, tc.window, channelsPillNow); got != tc.want {
				t.Fatalf("state = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChannelsRowAggregateWorstPillWins(t *testing.T) {
	fresh := channelsPillNow.Add(-time.Hour)
	allFresh := channelsEvidence{Status: "active", ChatEnabled: true, LastBooking: fresh, LastARI: fresh, LastSync: fresh}
	cases := []struct {
		name string
		ev   channelsEvidence
		want string
	}{
		{"all pills fresh is connected", allFresh, "channels.status.connected"},
		{"one stale pill makes the row stale", channelsEvidence{Status: "active", ChatEnabled: true, LastBooking: fresh, LastARI: channelsPillNow.Add(-20 * time.Hour), LastSync: fresh}, "channels.status.stale"},
		{"one verifying pill needs reconnect", channelsEvidence{Status: channex.ConnectionVerifying, ChatEnabled: true, LastBooking: fresh, LastARI: fresh, LastSync: fresh}, "channels.status.reconnect"},
		{"error status needs reconnect", channelsEvidence{Status: channex.ConnectionError, ChatEnabled: true}, "channels.status.reconnect"},
		{"no evidence yet is messages pending", channelsEvidence{Status: "active", ChatEnabled: true}, "channels.status.messages_pending"},
		{"chat disabled is not connected", channelsEvidence{Status: "active", ChatEnabled: false, LastBooking: fresh, LastARI: fresh, LastSync: fresh}, "channels.status.messages_pending"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := channelsRowAggregate(tc.ev, channelsPillNow).StatusKey; got != tc.want {
				t.Fatalf("status = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChannelsPillsChatAndReviews(t *testing.T) {
	fresh := channelsPillNow.Add(-time.Hour)
	ev := channelsEvidence{Status: "active", ChatEnabled: true, LastBooking: fresh, LastARI: fresh, LastSync: fresh, LastReviewReply: fresh}
	pills := channelsPills(true, ev, channelsPillNow)
	if len(pills) != 4 {
		t.Fatalf("pills = %d, want 4 (no review autopilot pill)", len(pills))
	}
	if pills[2].StateKey != channelsStateOK || pills[3].StateKey != channelsStateOK {
		t.Fatalf("chat and reviews = %q, %q; want both ok", pills[2].StateKey, pills[3].StateKey)
	}

	ev.ChatEnabled = false
	pills = channelsPills(true, ev, channelsPillNow)
	if pills[2].StateKey != channelsStateWaiting {
		t.Fatalf("chat with channel disabled = %q, want waiting", pills[2].StateKey)
	}
	if pills[3].StateKey != channelsStateWaiting {
		t.Fatalf("reviews with channel disabled = %q, want waiting", pills[3].StateKey)
	}

	off := channelsPills(false, channelsEvidence{}, channelsPillNow)
	for _, p := range off {
		if p.StateKey != channelsStateOff {
			t.Fatalf("unmapped pill %s = %q, want off", p.LabelKey, p.StateKey)
		}
	}
}

func TestReviewsPillFollowsServiceEvidence(t *testing.T) {
	fresh := channelsPillNow.Add(-time.Hour)
	cases := []struct {
		name string
		ev   channelsEvidence
		want string
	}{
		{"pending map never reads working", channelsEvidence{Status: "pending", ChatEnabled: true, LastReviewReply: fresh}, channelsStateWaiting},
		{"paused map shows paused", channelsEvidence{Status: "paused", ChatEnabled: true, LastReviewReply: fresh}, channelsStatePaused},
		{"verifying map shows verifying", channelsEvidence{Status: channex.ConnectionVerifying, ChatEnabled: true, LastReviewReply: fresh}, channelsStateVerifying},
		{"error map needs reconnect", channelsEvidence{Status: channex.ConnectionError, ChatEnabled: true, LastReviewReply: fresh}, channelsStateReconnect},
		{"active without review replies waits", channelsEvidence{Status: "active", ChatEnabled: true}, channelsStateWaiting},
		{"recent review reply is working", channelsEvidence{Status: "active", ChatEnabled: true, LastReviewReply: channelsPillNow.Add(-7 * 24 * time.Hour)}, channelsStateOK},
		{"old review reply is stale", channelsEvidence{Status: "active", ChatEnabled: true, LastReviewReply: channelsPillNow.Add(-60 * 24 * time.Hour)}, channelsStateStale},
		{"chat disabled waits even with replies", channelsEvidence{Status: "active", ChatEnabled: false, LastReviewReply: fresh}, channelsStateWaiting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := channelsPills(true, tc.ev, channelsPillNow)[3].StateKey; got != tc.want {
				t.Fatalf("reviews = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseEvidenceStamp(t *testing.T) {
	cases := map[string]bool{
		"2026-12-10T10:00:00Z":       true,
		"2026-12-10 10:00:00+01":     true,
		"2026-12-10 10:00:00.123+00": true,
		"2026-12-10 10:00:00":        true,
		"":                           false,
		"not a timestamp":            false,
	}
	for raw, ok := range cases {
		got := parseEvidenceStamp(raw)
		if ok == got.IsZero() {
			t.Fatalf("parseEvidenceStamp(%q) = %v, want readable=%v", raw, got, ok)
		}
	}
}
