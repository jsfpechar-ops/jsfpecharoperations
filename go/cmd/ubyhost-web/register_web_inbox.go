package main

// Unified Inbox (Ultra): one page for OTA guest threads, live SSE stream,
// free-text host composer + inline Leon draft editing, and Leon/Guide settings.
// Every route checks the inbox capability, ownership, and CSRF inside inbox.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
)

// sharedInboxBroker bridges background PMS message ingestion/auto-drafting and
// live SSE clients subscribed on GET /inbox/events.
var sharedInboxBroker = inbox.NewBroker()

func init() {
	registerRoutes(registerWebInboxRoutes)
}

func registerWebInboxRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	baseURL := os.Getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	client := &channex.Client{BaseURL: baseURL, APIKey: os.Getenv("CHANNEX_API_KEY")}
	gw := aigateway.New(pool, aigateway.ConfigFromEnv(os.LookupEnv))
	deps := inbox.InboxDeps{
		Pool:    pool,
		Getenv:  os.Getenv,
		Now:     time.Now,
		Sender:  client,
		Drafter: inbox.GatewayDrafter{GW: gw, Pool: pool, Getenv: os.Getenv, Now: time.Now},
		Broker:  sharedInboxBroker,
	}
	mux.Handle("GET /inbox", m.wrap("/inbox", inbox.InboxListHandler(deps)))
	mux.Handle("GET /inbox/events", m.wrap("/inbox/events", inbox.InboxEventsHandler(deps)))
	mux.Handle("GET /inbox/settings", m.wrap("/inbox/settings", inbox.InboxSettingsPageHandler(deps)))
	mux.Handle("POST /inbox/settings/leon", m.wrap("/inbox/settings/leon", inbox.InboxLeonSettingsPostHandler(deps)))
	mux.Handle("POST /inbox/settings/journey", m.wrap("/inbox/settings/journey", inbox.InboxJourneySettingsPostHandler(deps)))
	mux.Handle("POST /inbox/settings/guide", m.wrap("/inbox/settings/guide", inbox.InboxWorkspaceGuidePostHandler(deps)))
	mux.Handle("POST /inbox/settings/guide/{id}/delete", m.wrap("/inbox/settings/guide/{id}/delete", inbox.InboxWorkspaceGuideDeleteHandler(deps)))
	mux.Handle("GET /inbox/{id}", m.wrap("/inbox/{id}", inbox.InboxThreadHandler(deps)))
	mux.Handle("POST /inbox/{id}/send", m.wrap("/inbox/{id}/send", inbox.InboxSendHandler(deps)))
	mux.Handle("POST /inbox/{id}/reply", m.wrap("/inbox/{id}/reply", inbox.InboxReplyHandler(deps)))
	mux.Handle("POST /inbox/{id}/draft", m.wrap("/inbox/{id}/draft", inbox.InboxDraftHandler(deps)))
	mux.Handle("POST /inbox/{id}/teach", m.wrap("/inbox/{id}/teach", inbox.InboxTeachHandler(deps)))
	mux.Handle("POST /inbox/{id}/correct", m.wrap("/inbox/{id}/correct", inbox.InboxCorrectHandler(deps)))
}
