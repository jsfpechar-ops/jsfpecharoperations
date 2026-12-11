package pmsweb

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// channelsChannels are the OTAs the headless iFrame offers: Booking.com, Airbnb, Vrbo.
var channelsChannels = []string{"BDC", "ABB", "VRB"}

// scope runs the login, plan, and tenant checks in order. It writes the failure response itself.
func (d ChannelsDeps) scope(w http.ResponseWriter, r *http.Request, at time.Time) (channelsScope, bool) {
	h, err := d.loginHost(w, r, at)
	if err != nil {
		log.Printf("channels login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return channelsScope{}, false
	}
	if h == nil {
		return channelsScope{}, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if caps := billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv); !caps.HasPMS {
		http.NotFound(w, r)
		return channelsScope{}, false
	}
	aptID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || aptID <= 0 {
		http.NotFound(w, r)
		return channelsScope{}, false
	}
	name, found, err := d.apts().ApartmentName(r.Context(), aptID, h.Workspace.ID)
	if err != nil {
		log.Printf("channels apartment lookup: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return channelsScope{}, false
	}
	if !found {
		http.NotFound(w, r)
		return channelsScope{}, false
	}
	return channelsScope{host: h, aptID: aptID, name: name}, true
}

func (d ChannelsDeps) baseData(ctx context.Context, sc channelsScope) (channelsPageData, error) {
	pm, err := d.store().GetPropertyMap(ctx, sc.host.Workspace.ID, sc.aptID, channexProviderName)
	mapped := err == nil
	health := channex.HealthFromPropertyMap(pm, mapped)
	status := "channels.status.not_connected"
	badge := channelsBadgeOff
	done := 0
	ev := channelsEvidence{Status: pm.Status, ChatEnabled: pm.ChatEnabled}
	switch {
	case err == nil:
		if d.Pool != nil {
			if serr := fillChannelsStamps(ctx, d.Pool, sc.host.Workspace.ID, sc.aptID, &ev); serr != nil {
				return channelsPageData{}, serr
			}
		}
		agg := channelsRowAggregate(ev, time.Now())
		status, _, _ = channelsDisplay(pm.Status, agg)
		badge, done = agg.BadgeClass, agg.Done
	case !errors.Is(err, pms.ErrNotFound):
		return channelsPageData{}, err
	}
	base := fmt.Sprintf("/apartments/%d", sc.aptID)
	return channelsPageData{
		ApartmentName:  sc.name,
		StatusKey:      status,
		ConnectPath:    base + "/channels/connect",
		SyncPath:       base + "/channels/sync",
		BackPath:       base,
		HubPath:        "/apartments",
		StatusBadge:    badge,
		Steps:          channelsSteps(done),
		Pills:          channelsPills(mapped, ev, time.Now()),
		NeedsReconnect: health.NeedsReconnect,
	}, nil
}

const defaultChannelsCSPPrefix = "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com "
const defaultChannelsCSPSuffix = "; connect-src 'self' https://challenges.cloudflare.com"

// AppInstaller is optionally implemented by providers that support activating
// messaging/reviews applications per property (such as Channex Messages).
type AppInstaller interface {
	InstallApplication(ctx context.Context, propertyID, applicationCode string) error
}

func (d ChannelsDeps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data channelsPageData, at time.Time) {
	// Preserve the full application CSP while extending only frame-src for the
	// configured Channex origin.
	w.Header().Set("Content-Security-Policy", defaultChannelsCSPPrefix+d.frameSrc()+defaultChannelsCSPSuffix)
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data)
	} else {
		page := layout.Page{
			Title:    channelsCatalog.T(hostweb.Lang(r), "channels.title", nil),
			Nav:      "apartments",
			BodyKind: "detail",
			V2:       true,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, channelsTemplates, "channels", data)
	}
	if err != nil {
		log.Printf("channels render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// ChannelsPageHandler handles GET /apartments/{id}/channels.
func ChannelsPageHandler(deps ChannelsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		data, err := deps.baseData(r.Context(), sc)
		if err != nil {
			log.Printf("channels status: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		deps.respond(w, r, sc.host, data, at)
	}
}

// ChannelsConnectHandler handles POST /apartments/{id}/channels/connect. It is idempotent:
// a repeat call reuses the stored workspace and property map and mints a fresh token.
func ChannelsConnectHandler(deps ChannelsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		ctx := r.Context()
		ownerID := sc.host.Workspace.ID
		ws, err := pms.ProvisionWorkspace(ctx, deps.store(), deps.Provider, ownerID, channexProviderName, channelsWorkspaceTitle, at)
		if err != nil {
			log.Printf("channels provision workspace: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		existing, getErr := deps.store().GetPropertyMap(ctx, ownerID, sc.aptID, channexProviderName)
		if getErr != nil && !errors.Is(getErr, pms.ErrNotFound) {
			log.Printf("channels load property map: %v", getErr)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		var pm pms.PropertyMapRecord
		isReconnect := getErr == nil && pms.ReconnectEligible(existing)
		if isReconnect {
			pm = existing
		} else {
			pm, err = pms.ProvisionApartment(ctx, deps.store(), deps.Provider, ownerID, sc.aptID, channexProviderName, sc.name, channelsCurrency, channelsTimezone, channelsMaxAdults, at)
		}
		if err != nil {
			log.Printf("channels provision or reconnect apartment: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		chatReady := pm.ChatEnabled
		if !pm.ChatEnabled {
			if installer, ok := deps.Provider.(AppInstaller); ok {
				if ierr := installer.InstallApplication(ctx, pm.ExternalPropertyID, "channex_messages"); ierr != nil {
					log.Printf("channels install messages app on apt %d: %v", sc.aptID, ierr)
					if updated, changed := channex.ApplyProviderError(pm, ierr, at); changed {
						if uerr := deps.store().UpsertPropertyMap(ctx, updated); uerr != nil {
							log.Printf("channels persist error status on apt %d: %v", sc.aptID, uerr)
						} else {
							pm = updated
						}
					}
				} else {
					pm.ChatEnabled = true
					pm.UpdatedAt = at.UTC().Format(time.RFC3339)
					if uerr := deps.store().UpsertPropertyMap(ctx, pm); uerr != nil {
						log.Printf("channels persist chat_enabled on apt %d: %v", sc.aptID, uerr)
					} else {
						chatReady = true
					}
				}
			}
		}
		tok, err := deps.Provider.CreateOneTimeToken(ctx, pm.ExternalPropertyID, ws.ExternalGroupID, sc.host.Account.Username)
		if err != nil {
			if updated, changed := channex.ApplyProviderError(pm, err, at); changed {
				if uerr := deps.store().UpsertPropertyMap(ctx, updated); uerr != nil {
					log.Printf("channels persist error status on apt %d: %v", sc.aptID, uerr)
				}
				data, berr := deps.baseData(ctx, sc)
				if berr == nil {
					data.Notice = "channels.notice.failed"
					data.ConnectFailed = true
					deps.respond(w, r, sc.host, data, at)
					return
				}
			}
			log.Printf("channels one-time token: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		if isReconnect {
			pm, err = pms.ReconnectApartmentAfterToken(ctx, deps.store(), ownerID, sc.aptID, channexProviderName, at)
			if err != nil {
				log.Printf("channels reconnect apartment %d: %v", sc.aptID, err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
		}
		if deps.OnConnected != nil {
			deps.OnConnected(ctx, ownerID, sc.aptID, pm)
		}
		data, err := deps.baseData(ctx, sc)
		if err != nil {
			log.Printf("channels status: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		switch {
		case pm.Status == channex.ConnectionVerifying:
			data.Notice = "channels.notice.verifying"
		case chatReady:
			data.Notice = "channels.notice.connected"
		default:
			data.Notice = "channels.notice.messages_pending"
		}
		data.FrameURL = channex.ChannelIFrameURL(deps.frameBase(), tok.Token, pm.ExternalPropertyID, ws.ExternalGroupID, channelsChannels)
		deps.respond(w, r, sc.host, data, at)
	}
}

// ChannelsHubHandler keeps the old portfolio URL working. The property list shows every
// apartment's Kanály status, so GET /channels sends visitors there.
func ChannelsHubHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/apartments", http.StatusFound)
	}
}

// ChannelsSyncHandler handles POST /apartments/{id}/channels/sync.
func ChannelsSyncHandler(deps ChannelsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		data, err := deps.baseData(r.Context(), sc)
		if err != nil {
			log.Printf("channels status: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		_, failed, err := deps.Feed.PollUnackedFeed(r.Context())
		if err != nil || failed > 0 {
			if err != nil {
				log.Printf("channels feed sync: %v", err)
				if pm, perr := deps.store().GetPropertyMap(r.Context(), sc.host.Workspace.ID, sc.aptID, channexProviderName); perr == nil {
					if updated, changed := channex.ApplyProviderError(pm, err, at); changed {
						if uerr := deps.store().UpsertPropertyMap(r.Context(), updated); uerr != nil {
							log.Printf("channels persist error status on apt %d: %v", sc.aptID, uerr)
						} else if refreshed, berr := deps.baseData(r.Context(), sc); berr == nil {
							data = refreshed
						}
					}
				}
			}
			data.Notice = "channels.notice.failed"
		} else {
			data.Notice = "channels.notice.synced"
			data.LastSync = at.UTC().Format("2006-01-02 15:04 UTC")
		}
		deps.respond(w, r, sc.host, data, at)
	}
}
