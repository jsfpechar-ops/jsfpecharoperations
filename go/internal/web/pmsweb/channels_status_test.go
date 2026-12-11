package pmsweb

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
)

func TestChannelsSnapshotStates(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour)
	healthy := channelsEvidence{Status: "active", ChatEnabled: true, LastBooking: fresh, LastARI: fresh, LastSync: fresh, LastReviewReply: fresh}
	en := func(key string) string { return channelsCatalog.T("en", key, nil) }

	withStatus := func(ev channelsEvidence, status string) channelsEvidence {
		ev.Status = status
		return ev
	}
	cases := []struct {
		name   string
		mapped bool
		ev     channelsEvidence
		status string
		tone   string
		chip   string
		done   int
	}{
		{"not connected", false, channelsEvidence{}, "channels.status.not_connected", "off", "st n", 0},
		{"connected", true, healthy, "channels.status.connected", "ok", "st g", 4},
		{"verifying", true, withStatus(healthy, channex.ConnectionVerifying), "channels.pill.verifying", "warn", "st n", 2},
		{"action needed", true, withStatus(healthy, channex.ConnectionError), "channels.status.reconnect", "bad", "st r", 2},
		{"stale stamps", true, channelsEvidence{Status: "active", ChatEnabled: true, LastBooking: now.Add(-72 * time.Hour), LastARI: fresh, LastSync: fresh}, "channels.status.stale", "warn", "st n", 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := channelsSnapshot("en", tc.mapped, tc.ev, now, true)
			if snap.Status != en(tc.status) {
				t.Fatalf("status = %q, want %q", snap.Status, en(tc.status))
			}
			if snap.Tone != tc.tone || snap.ChipClass != tc.chip {
				t.Fatalf("tone/chip = %q/%q, want %q/%q", snap.Tone, snap.ChipClass, tc.tone, tc.chip)
			}
			if got := countDone(snap.Steps); got != tc.done {
				t.Fatalf("done steps = %d, want %d", got, tc.done)
			}
			if len(snap.Pills) != 4 {
				t.Fatalf("pills = %d, want 4", len(snap.Pills))
			}
		})
	}
}

func TestChannelsSnapshotListOmitsPills(t *testing.T) {
	snap := channelsSnapshot("en", true, channelsEvidence{Status: "active"}, time.Now(), false)
	if snap.Pills != nil {
		t.Fatalf("list snapshot carries %d pills, want none", len(snap.Pills))
	}
	if snap.Text.Connect == "" || snap.Text.Heading == "" {
		t.Fatal("snapshot text labels are empty")
	}
}

func TestChannelsSnapshotChatWaitsForChannel(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour)
	ev := channelsEvidence{Status: "active", ChatEnabled: false, LastBooking: fresh, LastARI: fresh, LastSync: fresh}
	snap := channelsSnapshot("en", true, ev, now, true)
	for _, p := range snap.Pills {
		if p.Label == channelsCatalog.T("en", "channels.pill.chat", nil) && p.State != channelsCatalog.T("en", channelsStateWaiting, nil) {
			t.Fatalf("chat pill = %q, want waiting while chat is off", p.State)
		}
	}
}

func TestChannelsHubRedirectsToPropertyList(t *testing.T) {
	rec := httptest.NewRecorder()
	ChannelsHubHandler()(rec, httptest.NewRequest(http.MethodGet, "/channels", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/apartments" {
		t.Fatalf("Location = %q, want /apartments", loc)
	}
}

func TestChannelsEmbedUnavailableOnlyAfterFailedConnect(t *testing.T) {
	raw, err := os.ReadFile("templates/channels.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, "<p class=\"ui-sub\">{{t \"channels.frame.unavailable\"}}</p>") {
		t.Fatal("embed page still shows the unavailable text outside a failed connect")
	}
	if !strings.Contains(s, "{{else if .ConnectFailed}}") {
		t.Fatal("unavailable card is not gated on ConnectFailed")
	}
	if !strings.Contains(s, `{{t "channels.nav.all"}}`) {
		t.Fatal("breadcrumb missing")
	}
}

func countDone(steps []ChannelsStep) int {
	n := 0
	for _, s := range steps {
		if s.Done {
			n++
		}
	}
	return n
}
