package pmsweb

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

const channelsHubSQL = `SELECT a.id, COALESCE(a.internal_name, ''), COALESCE(c.title, ''),
	pm.apartment_id IS NOT NULL, COALESCE(pm.chat_enabled, false), COALESCE(pm.status, ''),
	COALESCE((SELECT MAX(r.updated_at)::text FROM reservation r WHERE r.apartment_id = a.id AND r.source = 'channex'), ''),
	COALESCE((SELECT MAX(o.processed_at)::text FROM pms_ari_outbox o WHERE o.apartment_id = a.id AND o.owner_user_id = a.owner_user_id AND o.state = 'synced'), ''),
	COALESCE(pm.last_sync_at::text, '')
FROM apartment a
LEFT JOIN pms_property_map pm ON pm.apartment_id = a.id AND pm.owner_user_id = a.owner_user_id
LEFT JOIN pms_space_category c ON c.id = a.space_category_id
WHERE a.owner_user_id = $1 AND a.archived_at IS NULL
ORDER BY a.internal_name, a.id`

// channelsStep is one stage of the Channex onboarding; Done marks completed stages.
type channelsStep struct {
	LabelKey string
	Done     bool
}

var channelsStepKeys = []string{"channels.step.connect", "channels.step.import", "channels.step.confirm", "channels.step.live"}

const (
	channelsBadgeOff     = "ui-badge ui-badge-neutral"
	channelsBadgeOK      = "ui-badge ui-badge-done"
	channelsBadgeWaiting = "ui-badge ui-badge-attention"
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

// channelsAggregate is the hub row status and the apartment page status, both taken
// from the worst pill state.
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
func (d ChannelsDeps) fillChannelsStamps(ctx context.Context, ownerID, aptID int64, ev *channelsEvidence) error {
	var booking, ari, sync string
	if err := d.Pool.QueryRow(ctx, channelsStampsSQL, ownerID, aptID, channexProviderName).Scan(&booking, &ari, &sync); err != nil {
		return err
	}
	ev.LastBooking = parseEvidenceStamp(booking)
	ev.LastARI = parseEvidenceStamp(ari)
	ev.LastSync = parseEvidenceStamp(sync)

	var reviewReply string
	if err := d.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(r.replied_at), '') FROM pms_review r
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

type channelsHubRow struct {
	Name         string
	Category     string
	StatusKey    string
	BadgeClass   string
	SyncKey      string
	Mapped       bool
	NeedsSetup   bool
	ConnectPath  string
	ManagePath   string
	CalendarPath string
}

type channelsHubData struct {
	Rows         []channelsHubRow
	Total        int
	Connected    int
	Pending      int
	NotConnected int
	NeedsSetup   int
	Steps        []channelsStep
}

// ChannelsHubHandler handles GET /channels, the portfolio view of every property's channel status.
func ChannelsHubHandler(deps ChannelsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.hubScope(w, r, at)
		if !ok {
			return
		}
		rows, err := deps.hubRows(r.Context(), h.Workspace.ID)
		if err != nil {
			log.Printf("channels hub rows: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		data := buildChannelsHub(rows)
		page := layout.Page{
			Title:    channelsCatalog.T(hostweb.Lang(r), "channels.hub.title", nil),
			Nav:      "channels",
			BodyKind: "detail",
			V2:       true,
		}
		if err := layout.Render(w, r, layout.Env{Pool: deps.Pool, Getenv: deps.getenv, Now: at}, h, page, channelsTemplates, "channels_hub", data); err != nil {
			log.Printf("channels hub render: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	}
}

// hubScope runs the login and plan checks for the portfolio page. It writes the failure response itself.
func (d ChannelsDeps) hubScope(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, err := d.loginHost(w, r, at)
	if err != nil {
		log.Printf("channels hub login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	if h == nil {
		return nil, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if caps := billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv); !caps.HasPMS {
		http.NotFound(w, r)
		return nil, false
	}
	return h, true
}

func (d ChannelsDeps) hubRows(ctx context.Context, ownerID int64) ([]channelsHubRow, error) {
	if d.Pool == nil {
		return nil, errors.New("channels hub: no database pool")
	}
	rows, err := d.Pool.Query(ctx, channelsHubSQL, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channelsHubRow
	for rows.Next() {
		var id int64
		var name, category, pmStatus, lastBooking, lastARI, lastSync string
		var mapped, chat bool
		if err := rows.Scan(&id, &name, &category, &mapped, &chat, &pmStatus, &lastBooking, &lastARI, &lastSync); err != nil {
			return nil, err
		}
		ev := channelsEvidence{
			Status:      pmStatus,
			ChatEnabled: chat,
			LastBooking: parseEvidenceStamp(lastBooking),
			LastARI:     parseEvidenceStamp(lastARI),
			LastSync:    parseEvidenceStamp(lastSync),
		}
		row := channelsHubRow{
			Name:         name,
			Category:     category,
			Mapped:       mapped,
			ConnectPath:  fmt.Sprintf("/apartments/%d/channels/connect", id),
			ManagePath:   fmt.Sprintf("/apartments/%d/channels", id),
			CalendarPath: fmt.Sprintf("/calendar?apartment_id=%d", id),
		}
		if !mapped {
			row.StatusKey, row.BadgeClass, row.SyncKey = "channels.status.not_connected", "ui-badge ui-badge-neutral", "channels.hub.sync_off"
			row.NeedsSetup = true
		} else {
			agg := channelsRowAggregate(ev, time.Now())
			row.StatusKey, row.BadgeClass, row.SyncKey, row.NeedsSetup = agg.StatusKey, agg.BadgeClass, agg.SyncKey, agg.NeedsSetup
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func buildChannelsHub(rows []channelsHubRow) channelsHubData {
	data := channelsHubData{Rows: rows, Total: len(rows), Steps: channelsSteps(0)}
	for _, row := range rows {
		switch {
		case !row.Mapped:
			data.NotConnected++
		case row.NeedsSetup:
			data.Pending++
		default:
			data.Connected++
		}
		if row.NeedsSetup {
			data.NeedsSetup++
		}
	}
	return data
}
