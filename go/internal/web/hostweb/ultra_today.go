package hostweb

import (
	"context"
	_ "embed"
	"encoding/json"
	"sort"
)

//go:embed ultra_today_i18n.json
var ultraTodayI18nJSON []byte

const (
	ultraToneCoral  = "coral"
	ultraToneAction = "action"
	ultraToneOK     = "ok"
	ultraToneWarn   = "warn"

	ultraPriorityUpset    = 100
	ultraPriorityFiled    = 90
	ultraPriorityReply    = 70
	ultraPriorityAlert    = 60
	ultraPriorityRoutine  = 30
	ultraSeverityWarning  = "warning"
	ultraActionReviewKey  = "ultra.action.review_draft"
	ultraActionStayKey    = "ultra.action.open_stay"
	ultraActionGuestKey   = "ultra.action.remind_guest"
	ultraActionChannelKey = "ultra.action.check_channels"
)

// UltraTodayTile is one quiet summary tile. Tiles never carry money.
type UltraTodayTile struct {
	Key   string
	Label string
	Count int
	Tone  string
	Href  string
}

// UltraActionItem is one row of the unified "What needs you" queue.
type UltraActionItem struct {
	Kind        string
	Severity    string
	Title       string
	Subtitle    string
	ActionLabel string
	ActionHref  string
	Priority    int
}

// UltraTodayView is what the Ultra command center renders.
type UltraTodayView struct {
	Tiles          []UltraTodayTile
	Queue          []UltraActionItem
	AllSyncedLabel string
	ClearLine      string
	Receipt        Receipt24h
	ReceiptLine    string
}

// UltraTodayStore is the narrow read surface the command center needs. Every
// method must scope its rows to the given owner.
type UltraTodayStore interface {
	NeedsReplyItems(ctx context.Context, ownerID int64, lang string) ([]UltraActionItem, error)
	OpenPMSExceptions(ctx context.Context, ownerID int64, lang string) ([]UltraActionItem, error)
	ChannelErrorCount(ctx context.Context, ownerID int64) (int, error)
}

// ultraPriorityFor orders queue kinds: upset or emergency first, then filed
// stay changes and overdue UbyPort, then guest replies, then PMS alerts, then
// routine arrivals and reminders.
func ultraPriorityFor(kind string) int {
	switch kind {
	case "upset", "emergency":
		return ultraPriorityUpset
	case "pms_filed_stay_changed", "overdue_ubyport":
		return ultraPriorityFiled
	case "ask_host", "needs_host":
		return ultraPriorityReply
	case "pms_ari_failed", "pms_contact_masked", "pms_low_review":
		return ultraPriorityAlert
	}
	return ultraPriorityRoutine
}

// MergeUltraActionQueue returns a copy of items sorted by priority, highest
// first. Ties keep their input order.
func MergeUltraActionQueue(items []UltraActionItem) []UltraActionItem {
	out := make([]UltraActionItem, len(items))
	copy(out, items)
	for i := range out {
		out[i].Priority = ultraPriorityFor(out[i].Kind)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Priority > out[j].Priority
	})
	return out
}

// BuildUltraToday assembles the four summary tiles and the merged queue for
// one owner. arrivingToday and policeDue come from the existing dashboard
// data; threads, PMS exceptions and channel errors come from the store.
func BuildUltraToday(ctx context.Context, store UltraTodayStore, ownerID int64, arrivingToday, policeDue int, existingItems []UltraActionItem, lang string) (UltraTodayView, error) {
	replies, err := store.NeedsReplyItems(ctx, ownerID, lang)
	if err != nil {
		return UltraTodayView{}, err
	}
	exceptions, err := store.OpenPMSExceptions(ctx, ownerID, lang)
	if err != nil {
		return UltraTodayView{}, err
	}
	channelErrors, err := store.ChannelErrorCount(ctx, ownerID)
	if err != nil {
		return UltraTodayView{}, err
	}
	alerts := len(exceptions) + channelErrors

	all := make([]UltraActionItem, 0, len(replies)+len(exceptions)+len(existingItems))
	all = append(all, replies...)
	all = append(all, exceptions...)
	all = append(all, existingItems...)

	labels := ultraTodayLabels(lang)
	return UltraTodayView{
		Tiles:          ultraTodayTiles(labels, len(replies), arrivingToday, policeDue, alerts),
		Queue:          MergeUltraActionQueue(all),
		AllSyncedLabel: labels["ultra.tile.all_synced"],
		ClearLine:      labels["ultra.clear.line"],
	}, nil
}

func ultraTodayTiles(labels map[string]string, needsReply, arrivingToday, policeDue, channelAlerts int) []UltraTodayTile {
	replyTone := ""
	if needsReply > 0 {
		replyTone = ultraToneCoral
	}
	policeTone := ""
	if policeDue > 0 {
		policeTone = ultraToneAction
	}
	alertTone := ultraToneOK
	if channelAlerts > 0 {
		alertTone = ultraToneWarn
	}
	return []UltraTodayTile{
		{Key: "needs_reply", Label: labels["ultra.tile.needs_reply"], Count: needsReply, Tone: replyTone, Href: "/inbox"},
		{Key: "arriving_today", Label: labels["ultra.tile.arriving_today"], Count: arrivingToday, Href: "/?window=today"},
		{Key: "police_due", Label: labels["ultra.tile.police_due"], Count: policeDue, Tone: policeTone, Href: "/reservations"},
		{Key: "channel_alerts", Label: labels["ultra.tile.channel_alerts"], Count: channelAlerts, Tone: alertTone, Href: "/apartments"},
	}
}

var ultraTodayCatalog = loadUltraTodayCatalog()

func loadUltraTodayCatalog() map[string]map[string]string {
	catalog := map[string]map[string]string{}
	if err := json.Unmarshal(ultraTodayI18nJSON, &catalog); err != nil {
		panic("ultra_today_i18n.json: " + err.Error())
	}
	return catalog
}

func ultraTodayLabels(lang string) map[string]string {
	if lang == "cs" {
		return ultraTodayCatalog["cs"]
	}
	return ultraTodayCatalog["en"]
}

func ultraLabel(lang, key string) string {
	return ultraTodayLabels(lang)[key]
}
