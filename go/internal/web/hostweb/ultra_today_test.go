package hostweb

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

var ultraMoneyTokens = []string{"Kč", "CZK", "EUR", "$", "revenue"}

type fakeUltraStore struct {
	ownerCalls    []int64
	threads       map[int64][]UltraActionItem
	exceptions    map[int64][]UltraActionItem
	channelErrors map[int64]int
}

func (f *fakeUltraStore) NeedsReplyItems(_ context.Context, ownerID int64, _ string) ([]UltraActionItem, error) {
	f.ownerCalls = append(f.ownerCalls, ownerID)
	return f.threads[ownerID], nil
}

func (f *fakeUltraStore) OpenPMSExceptions(_ context.Context, ownerID int64, _ string) ([]UltraActionItem, error) {
	f.ownerCalls = append(f.ownerCalls, ownerID)
	return f.exceptions[ownerID], nil
}

func (f *fakeUltraStore) ChannelErrorCount(_ context.Context, ownerID int64) (int, error) {
	f.ownerCalls = append(f.ownerCalls, ownerID)
	return f.channelErrors[ownerID], nil
}

func TestUltraTodayFourTilesWithoutMoney(t *testing.T) {
	store := &fakeUltraStore{}
	wantKeys := []string{"needs_reply", "arriving_today", "police_due", "channel_alerts"}
	for _, lang := range []string{"en", "cs"} {
		view, err := BuildUltraToday(context.Background(), store, 1, 2, 1, nil, lang)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if len(view.Tiles) != 4 {
			t.Fatalf("%s: want 4 tiles, got %d", lang, len(view.Tiles))
		}
		for i, tile := range view.Tiles {
			if tile.Key != wantKeys[i] {
				t.Errorf("%s: tile %d key %q, want %q", lang, i, tile.Key, wantKeys[i])
			}
			if tile.Label == "" {
				t.Errorf("%s: tile %q has empty label", lang, tile.Key)
			}
			for _, token := range ultraMoneyTokens {
				if strings.Contains(tile.Label, token) {
					t.Errorf("%s: tile %q label %q contains money token %q", lang, tile.Key, tile.Label, token)
				}
			}
		}
	}
	fields := reflect.TypeOf(UltraTodayTile{})
	for i := 0; i < fields.NumField(); i++ {
		name := fields.Field(i).Name
		if strings.Contains(name, "Money") || strings.Contains(name, "Revenue") || strings.Contains(name, "Price") {
			t.Errorf("UltraTodayTile has money field %q", name)
		}
	}
}

func TestUltraTodayTones(t *testing.T) {
	empty := &fakeUltraStore{}
	view, _ := BuildUltraToday(context.Background(), empty, 1, 0, 0, nil, "en")
	if view.Tiles[0].Tone != "" || view.Tiles[2].Tone != "" {
		t.Errorf("idle reply/police tones: %q %q", view.Tiles[0].Tone, view.Tiles[2].Tone)
	}
	if view.Tiles[3].Tone != ultraToneOK {
		t.Errorf("no alerts tone = %q, want ok", view.Tiles[3].Tone)
	}

	busy := &fakeUltraStore{
		threads:       map[int64][]UltraActionItem{1: {{Kind: "needs_host", Title: "Guest"}}},
		channelErrors: map[int64]int{1: 1},
	}
	view, _ = BuildUltraToday(context.Background(), busy, 1, 0, 1, nil, "en")
	if view.Tiles[0].Tone != ultraToneCoral || view.Tiles[0].Count != 1 {
		t.Errorf("reply tile = %+v, want coral count 1", view.Tiles[0])
	}
	if view.Tiles[2].Tone != ultraToneAction {
		t.Errorf("police tone = %q, want action", view.Tiles[2].Tone)
	}
	if view.Tiles[3].Tone != ultraToneWarn || view.Tiles[3].Count != 1 {
		t.Errorf("alert tile = %+v, want warn count 1", view.Tiles[3])
	}
}

func TestUltraQueuePriorityOrder(t *testing.T) {
	items := []UltraActionItem{
		{Kind: "routine_arrival"},
		{Kind: "pms_ari_failed"},
		{Kind: "needs_host"},
		{Kind: "pms_filed_stay_changed"},
		{Kind: "upset"},
	}
	got := MergeUltraActionQueue(items)
	want := []string{"upset", "pms_filed_stay_changed", "needs_host", "pms_ari_failed", "routine_arrival"}
	for i, kind := range want {
		if got[i].Kind != kind {
			t.Fatalf("queue[%d] = %q, want %q", i, got[i].Kind, kind)
		}
		if i > 0 && got[i-1].Priority <= got[i].Priority {
			t.Errorf("priority not strict at %d: %d <= %d", i, got[i-1].Priority, got[i].Priority)
		}
	}
	if items[0].Kind != "routine_arrival" || items[0].Priority != 0 {
		t.Errorf("MergeUltraActionQueue mutated its input: %+v", items[0])
	}
}

func TestUltraTodayMergesCompliance(t *testing.T) {
	store := &fakeUltraStore{threads: map[int64][]UltraActionItem{1: {{Kind: "needs_host", Title: "Guest"}}}}
	existing := []UltraActionItem{{Kind: "routine_arrival", Title: "Check-in"}, {Kind: "upset", Title: "Escalation"}}
	view, err := BuildUltraToday(context.Background(), store, 1, 1, 0, existing, "cs")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Queue) != 3 || view.Queue[0].Title != "Escalation" || view.Queue[2].Title != "Check-in" {
		t.Errorf("unexpected queue: %+v", view.Queue)
	}
}

func TestUltraTodayCrossTenantIsolation(t *testing.T) {
	store := &fakeUltraStore{
		threads: map[int64][]UltraActionItem{
			1: {{Kind: "needs_host", Title: "Owner one guest"}},
			2: {{Kind: "needs_host", Title: "Owner two guest"}, {Kind: "needs_host", Title: "Owner two guest 2"}},
		},
		exceptions:    map[int64][]UltraActionItem{2: {{Kind: "pms_ari_failed", Title: "Other tenant alert"}}},
		channelErrors: map[int64]int{2: 3},
	}
	view, err := BuildUltraToday(context.Background(), store, 1, 0, 0, nil, "en")
	if err != nil {
		t.Fatal(err)
	}
	if view.Tiles[0].Count != 1 || view.Tiles[3].Count != 0 || view.Tiles[3].Tone != ultraToneOK {
		t.Errorf("owner 1 tiles leaked other tenant data: %+v", view.Tiles)
	}
	if len(view.Queue) != 1 || view.Queue[0].Title != "Owner one guest" {
		t.Errorf("owner 1 queue = %+v", view.Queue)
	}
	for _, id := range store.ownerCalls {
		if id != 1 {
			t.Errorf("store queried for owner %d, want only 1", id)
		}
	}
}

func TestUltraTodayI18nParity(t *testing.T) {
	var catalog map[string]map[string]string
	if err := json.Unmarshal(ultraTodayI18nJSON, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog["cs"]) == 0 || len(catalog["cs"]) != len(catalog["en"]) {
		t.Fatalf("cs has %d keys, en has %d", len(catalog["cs"]), len(catalog["en"]))
	}
	for key, en := range catalog["en"] {
		cs, ok := catalog["cs"][key]
		if !ok || cs == "" || en == "" {
			t.Errorf("key %q missing or empty (cs ok=%v)", key, ok)
		}
	}
	for key := range catalog["cs"] {
		if _, ok := catalog["en"][key]; !ok {
			t.Errorf("cs key %q has no en twin", key)
		}
	}
	if bytes.ContainsRune(ultraTodayI18nJSON, '\u2014') || bytes.ContainsRune(ultraTodayI18nJSON, '\u2013') {
		t.Error("ultra_today_i18n.json contains an em or en dash")
	}
}

func TestUltraTodaySQLScopedByOwner(t *testing.T) {
	queries := map[string]string{
		"needs_reply": ultraNeedsReplySQL,
		"exceptions":  ultraPMSExceptionSQL,
		"channels":    ultraChannelErrorSQL,
	}
	for name, sql := range queries {
		if !strings.Contains(sql, "owner_user_id = $1") {
			t.Errorf("%s query is not scoped by owner_user_id = $1", name)
		}
	}
	if !strings.Contains(ultraPMSExceptionSQL, `code LIKE 'pms\_%'`) {
		t.Error("exception query does not filter on pms_ codes")
	}
}
