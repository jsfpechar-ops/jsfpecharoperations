package pmsweb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
)

const channelsListSQL = `SELECT a.id, pm.apartment_id IS NOT NULL, COALESCE(pm.chat_enabled, false), COALESCE(pm.status, ''),
	COALESCE((SELECT MAX(r.updated_at)::text FROM reservation r WHERE r.apartment_id = a.id AND r.source = 'channex'), ''),
	COALESCE((SELECT MAX(o.processed_at)::text FROM pms_ari_outbox o WHERE o.apartment_id = a.id AND o.owner_user_id = a.owner_user_id AND o.state = 'synced'), ''),
	COALESCE(pm.last_sync_at::text, '')
FROM apartment a
LEFT JOIN pms_property_map pm ON pm.apartment_id = a.id AND pm.owner_user_id = a.owner_user_id AND pm.provider = $2
WHERE a.owner_user_id = $1 AND a.archived_at IS NULL`

// channelsStep is one stage of the Channex onboarding; Done marks completed stages.
type channelsStep struct {
	LabelKey string
	Done     bool
}

var channelsStepKeys = []string{"channels.step.connect", "channels.step.import", "channels.step.confirm", "channels.step.live"}

const (
	channelsBadgeOff     = "pill p-n"
	channelsBadgeOK      = "pill p-ok"
	channelsBadgeWaiting = "pill p-warn"
)

const (
	channelsBookingsWindow = 24 * time.Hour
	channelsPricesWindow   = 12 * time.Hour
	channelsChatWindow     = 24 * time.Hour
	channelsReviewsWindow  = 30 * 24 * time.Hour
)

const (
	channelsStateOK        = "channels.pill.ok"
	channelsStateWaiting   = "channels.pill.waiting"
	channelsStateStale     = "channels.pill.stale"
	channelsStatePaused    = "channels.pill.paused"
	channelsStateVerifying = "channels.pill.verifying"
	channelsStateReconnect = "channels.pill.reconnect"
	channelsStateOff       = "channels.pill.off"
)

const channelsStampsSQL = `SELECT COALESCE((SELECT MAX(r.updated_at)::text FROM reservation r WHERE r.apartment_id = pm.apartment_id AND r.source = 'channex'), ''),
	COALESCE((SELECT MAX(o.processed_at)::text FROM pms_ari_outbox o WHERE o.apartment_id = pm.apartment_id AND o.owner_user_id = pm.owner_user_id AND o.state = 'synced'), ''),
	COALESCE(pm.last_sync_at::text, '')
FROM pms_property_map pm
WHERE pm.owner_user_id = $1 AND pm.apartment_id = $2 AND pm.provider = $3`

// channelsEvidence is the runtime evidence behind the Live Sync Health pills. A zero time
// means no stamp was recorded for that feature.
type channelsEvidence struct {
	Status          string
	ChatEnabled     bool
	LastBooking     time.Time
	LastARI         time.Time
	LastSync        time.Time
	LastReviewReply time.Time
}

// channelsStateRank orders pill states so the worst one wins in the row aggregate.
var channelsStateRank = map[string]int{
	channelsStateOK:        0,
	channelsStatePaused:    1,
	channelsStateWaiting:   2,
	channelsStateStale:     3,
	channelsStateVerifying: 4,
	channelsStateReconnect: 5,
}

// channelsPillState derives one pill from the property-map status and the newest stamp
// for that feature. Only a stamp inside the window counts as working.
func channelsPillState(status string, last time.Time, window time.Duration, now time.Time) string {
	switch status {
	case channex.ConnectionError:
		return channelsStateReconnect
	case channex.ConnectionVerifying:
		return channelsStateVerifying
	case "paused":
		return channelsStatePaused
	case "active":
		switch {
		case last.IsZero():
			return channelsStateWaiting
		case now.Sub(last) <= window:
			return channelsStateOK
		default:
			return channelsStateStale
		}
	default:
		return channelsStateWaiting
	}
}

// channelsPillStates returns the bookings, prices and chat states. Chat only counts as
// working when the chat channel is enabled.
func channelsPillStates(ev channelsEvidence, now time.Time) (bookings, prices, chat string) {
	bookings = channelsPillState(ev.Status, ev.LastBooking, channelsBookingsWindow, now)
	prices = channelsPillState(ev.Status, ev.LastARI, channelsPricesWindow, now)
	chat = channelsPillState(ev.Status, ev.LastSync, channelsChatWindow, now)
	if !ev.ChatEnabled && chat == channelsStateOK {
		chat = channelsStateWaiting
	}
	return bookings, prices, chat
}

// channelsAggregate is the apartment status, taken from the worst pill state.
type channelsAggregate struct {
	StatusKey  string
	BadgeClass string
	SyncKey    string
	NeedsSetup bool
	Done       int
}

func channelsRowAggregate(ev channelsEvidence, now time.Time) channelsAggregate {
	bookings, prices, chat := channelsPillStates(ev, now)
	worst := channelsStateOK
	for _, s := range []string{bookings, prices, chat} {
		if channelsStateRank[s] > channelsStateRank[worst] {
			worst = s
		}
	}
	switch worst {
	case channelsStateReconnect, channelsStateVerifying:
		return channelsAggregate{"channels.status.reconnect", channelsBadgeWaiting, "channels.hub.sync_reconnect", true, 2}
	case channelsStateStale:
		return channelsAggregate{"channels.status.stale", channelsBadgeWaiting, "channels.hub.sync_stale", false, 4}
	case channelsStateOK:
		return channelsAggregate{"channels.status.connected", channelsBadgeOK, "channels.hub.sync_live", false, 4}
	default:
		return channelsAggregate{"channels.status.messages_pending", channelsBadgeWaiting, "channels.hub.sync_pending", true, 2}
	}
}

// channelsDisplay returns the status key, the strip tone (the data-state of the property
// pill) and the list chip class for one mapped apartment.
func channelsDisplay(pmStatus string, agg channelsAggregate) (key, tone, chip string) {
	if pmStatus == channex.ConnectionVerifying {
		return channelsStateVerifying, "warn", "st n"
	}
	switch agg.StatusKey {
	case "channels.status.connected":
		return agg.StatusKey, "ok", "st g"
	case "channels.status.reconnect":
		return agg.StatusKey, "bad", "st r"
	default:
		return agg.StatusKey, "warn", "st n"
	}
}

func channelsPillBadge(stateKey string) string {
	switch stateKey {
	case channelsStateOK:
		return channelsBadgeOK
	case channelsStateOff, channelsStatePaused:
		return channelsBadgeOff
	default:
		return channelsBadgeWaiting
	}
}

// channelsPills reports the four Live Sync Health pills for one apartment. Bookings,
// prices and chat come from runtime evidence; reviews come from the newest replied
// review and only count while the chat channel is enabled.
func channelsPills(mapped bool, ev channelsEvidence, now time.Time) []channelsPill {
	pill := func(labelKey, stateKey string) channelsPill {
		return channelsPill{LabelKey: labelKey, StateKey: stateKey, BadgeClass: channelsPillBadge(stateKey)}
	}
	if !mapped {
		return []channelsPill{
			pill("channels.pill.bookings", channelsStateOff),
			pill("channels.pill.prices", channelsStateOff),
			pill("channels.pill.chat", channelsStateOff),
			pill("channels.pill.reviews", channelsStateOff),
		}
	}
	bookings, prices, chat := channelsPillStates(ev, now)
	reviews := channelsStateWaiting
	switch ev.Status {
	case channex.ConnectionError:
		reviews = channelsStateReconnect
	case channex.ConnectionVerifying:
		reviews = channelsStateVerifying
	case "paused":
		reviews = channelsStatePaused
	case "active":
		if ev.ChatEnabled && !ev.LastReviewReply.IsZero() {
			reviews = channelsStateStale
			if now.Sub(ev.LastReviewReply) <= channelsReviewsWindow {
				reviews = channelsStateOK
			}
		}
	}
	return []channelsPill{
		pill("channels.pill.bookings", bookings),
		pill("channels.pill.prices", prices),
		pill("channels.pill.chat", chat),
		pill("channels.pill.reviews", reviews),
	}
}

// parseEvidenceStamp reads a stored timestamp. It accepts RFC 3339 and the Postgres text
// form. An unreadable or empty stamp returns the zero time.
func parseEvidenceStamp(raw string) time.Time {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

// fillChannelsStamps loads the newest booking, ARI and sync stamps for one apartment's map.
func fillChannelsStamps(ctx context.Context, pool *pgxpool.Pool, ownerID, aptID int64, ev *channelsEvidence) error {
	var booking, ari, sync string
	if err := pool.QueryRow(ctx, channelsStampsSQL, ownerID, aptID, channexProviderName).Scan(&booking, &ari, &sync); err != nil {
		return err
	}
	ev.LastBooking = parseEvidenceStamp(booking)
	ev.LastARI = parseEvidenceStamp(ari)
	ev.LastSync = parseEvidenceStamp(sync)

	var reviewReply string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(r.replied_at), '') FROM pms_review r
WHERE r.owner_user_id = $1 AND r.apartment_id = $2 AND r.reply_state = 'replied'`, ownerID, aptID).Scan(&reviewReply); err != nil {
		return err
	}
	ev.LastReviewReply = parseEvidenceStamp(reviewReply)
	return nil
}

func channelsSteps(done int) []channelsStep {
	out := make([]channelsStep, 0, len(channelsStepKeys))
	for i, k := range channelsStepKeys {
		out = append(out, channelsStep{LabelKey: k, Done: i < done})
	}
	return out
}

// ChannelsPill is one Live Sync Health pill, translated for the page language.
type ChannelsPill struct {
	Label, State, BadgeClass string
}

// ChannelsStep is one onboarding step, translated for the page language.
type ChannelsStep struct {
	Label string
	Done  bool
}

// ChannelsText holds the translated headings and actions of the property Kanály card.
type ChannelsText struct {
	Heading, Health, Progress, Connect, Sync string
}

// ChannelsSnapshot is one apartment's Kanály state as the property screens show it.
type ChannelsSnapshot struct {
	Mapped     bool
	Status     string // translated status line
	Tone       string // ok, warn, bad or off: the data-state of the property strip pill
	BadgeClass string // v2 pill class for the status line
	ChipClass  string // st g, st r or st n on the property list
	Steps      []ChannelsStep
	Pills      []ChannelsPill // only set for a single property
	Text       ChannelsText
}

func channelsSnapshot(lang string, mapped bool, ev channelsEvidence, now time.Time, withPills bool) ChannelsSnapshot {
	tr := func(key string) string { return channelsCatalog.T(lang, key, nil) }
	snap := ChannelsSnapshot{Mapped: mapped, Text: ChannelsText{
		Heading:  tr("channels.status.heading"),
		Health:   tr("channels.health.heading"),
		Progress: tr("channels.progress.heading"),
		Connect:  tr("channels.connect.submit"),
		Sync:     tr("channels.sync.submit"),
	}}
	statusKey, tone, chip, done := "channels.status.not_connected", "off", "st n", 0
	if mapped {
		agg := channelsRowAggregate(ev, now)
		statusKey, tone, chip = channelsDisplay(ev.Status, agg)
		done = agg.Done
	}
	snap.Status, snap.Tone, snap.ChipClass = tr(statusKey), tone, chip
	switch tone {
	case "ok":
		snap.BadgeClass = channelsBadgeOK
	case "off":
		snap.BadgeClass = channelsBadgeOff
	default:
		snap.BadgeClass = channelsBadgeWaiting
	}
	for _, s := range channelsSteps(done) {
		snap.Steps = append(snap.Steps, ChannelsStep{Label: tr(s.LabelKey), Done: s.Done})
	}
	if withPills {
		for _, p := range channelsPills(mapped, ev, now) {
			snap.Pills = append(snap.Pills, ChannelsPill{Label: tr(p.LabelKey), State: tr(p.StateKey), BadgeClass: p.BadgeClass})
		}
	}
	return snap
}

// ChannelsListSnapshots returns every apartment's Kanály state for the property list, keyed by apartment id.
func ChannelsListSnapshots(ctx context.Context, pool *pgxpool.Pool, ownerID int64, lang string, now time.Time) (map[int64]ChannelsSnapshot, error) {
	if pool == nil {
		return nil, errors.New("channels: no database pool")
	}
	rows, err := pool.Query(ctx, channelsListSQL, ownerID, channexProviderName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]ChannelsSnapshot{}
	for rows.Next() {
		var id int64
		var mapped, chat bool
		var pmStatus, booking, ari, sync string
		if err := rows.Scan(&id, &mapped, &chat, &pmStatus, &booking, &ari, &sync); err != nil {
			return nil, err
		}
		ev := channelsEvidence{
			Status:      pmStatus,
			ChatEnabled: chat,
			LastBooking: parseEvidenceStamp(booking),
			LastARI:     parseEvidenceStamp(ari),
			LastSync:    parseEvidenceStamp(sync),
		}
		out[id] = channelsSnapshot(lang, mapped, ev, now, false)
	}
	return out, rows.Err()
}

// ChannelsPropertySnapshot returns one apartment's Kanály state with its Live Sync Health pills.
func ChannelsPropertySnapshot(ctx context.Context, pool *pgxpool.Pool, ownerID, aptID int64, lang string, now time.Time) (ChannelsSnapshot, error) {
	if pool == nil {
		return ChannelsSnapshot{}, errors.New("channels: no database pool")
	}
	var pmStatus string
	var chat bool
	err := pool.QueryRow(ctx, `SELECT COALESCE(status, ''), COALESCE(chat_enabled, false) FROM pms_property_map
WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`, ownerID, aptID, channexProviderName).Scan(&pmStatus, &chat)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ChannelsSnapshot{}, err
	}
	mapped := err == nil
	ev := channelsEvidence{Status: pmStatus, ChatEnabled: chat}
	if mapped {
		if err := fillChannelsStamps(ctx, pool, ownerID, aptID, &ev); err != nil {
			return ChannelsSnapshot{}, err
		}
	}
	return channelsSnapshot(lang, mapped, ev, now, true), nil
}
