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
	pm.apartment_id IS NOT NULL, COALESCE(pm.chat_enabled, false), COALESCE(pm.status, '')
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

// channelsPills reports the four Live Sync Health pills for one apartment. A reconnect
// need marks bookings, prices and chat as waiting. Reviews follow an enabled chat channel.
func channelsPills(mapped, chatEnabled, needsReconnect bool) []channelsPill {
	pill := func(labelKey, stateKey, badge string) channelsPill {
		return channelsPill{LabelKey: labelKey, StateKey: stateKey, BadgeClass: badge}
	}
	if !mapped {
		return []channelsPill{
			pill("channels.pill.bookings", "channels.pill.off", channelsBadgeOff),
			pill("channels.pill.prices", "channels.pill.off", channelsBadgeOff),
			pill("channels.pill.chat", "channels.pill.off", channelsBadgeOff),
			pill("channels.pill.reviews", "channels.pill.off", channelsBadgeOff),
		}
	}
	chat := pill("channels.pill.chat", "channels.pill.waiting", channelsBadgeWaiting)
	if chatEnabled {
		chat = pill("channels.pill.chat", "channels.pill.ok", channelsBadgeOK)
	}
	bookings := pill("channels.pill.bookings", "channels.pill.ok", channelsBadgeOK)
	prices := pill("channels.pill.prices", "channels.pill.ok", channelsBadgeOK)
	reviews := pill("channels.pill.reviews", "channels.pill.waiting", channelsBadgeWaiting)
	if needsReconnect {
		bookings = pill("channels.pill.bookings", "channels.pill.waiting", channelsBadgeWaiting)
		prices = pill("channels.pill.prices", "channels.pill.waiting", channelsBadgeWaiting)
		chat = pill("channels.pill.chat", "channels.pill.waiting", channelsBadgeWaiting)
	} else if chatEnabled {
		reviews = pill("channels.pill.reviews", "channels.pill.ok", channelsBadgeOK)
	}
	return []channelsPill{bookings, prices, chat, reviews}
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
		var name, category, pmStatus string
		var mapped, chat bool
		if err := rows.Scan(&id, &name, &category, &mapped, &chat, &pmStatus); err != nil {
			return nil, err
		}
		row := channelsHubRow{
			Name:         name,
			Category:     category,
			Mapped:       mapped,
			ConnectPath:  fmt.Sprintf("/apartments/%d/channels/connect", id),
			ManagePath:   fmt.Sprintf("/apartments/%d/channels", id),
			CalendarPath: fmt.Sprintf("/calendar?apartment_id=%d", id),
		}
		switch {
		case !mapped:
			row.StatusKey, row.BadgeClass, row.SyncKey = "channels.status.not_connected", "ui-badge ui-badge-neutral", "channels.hub.sync_off"
			row.NeedsSetup = true
		case pmStatus == channex.ConnectionError:
			row.StatusKey, row.BadgeClass, row.SyncKey = "channels.status.reconnect", "ui-badge ui-badge-attention", "channels.hub.sync_reconnect"
			row.NeedsSetup = true
		case chat:
			row.StatusKey, row.BadgeClass, row.SyncKey = "channels.status.connected", "ui-badge ui-badge-done", "channels.hub.sync_live"
		default:
			row.StatusKey, row.BadgeClass, row.SyncKey = "channels.status.messages_pending", "ui-badge ui-badge-attention", "channels.hub.sync_pending"
			row.NeedsSetup = true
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
