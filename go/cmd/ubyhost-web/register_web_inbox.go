package main

// Unified Inbox (Ultra): one page for OTA guest threads. Every route checks the
// inbox capability, thread ownership and CSRF inside the inbox package.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
)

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
		Drafter: inbox.GatewayDrafter{GW: gw, Pool: pool},
	}
	mux.Handle("GET /inbox", m.wrap("/inbox", inbox.InboxListHandler(deps)))
	mux.Handle("GET /inbox/{id}", m.wrap("/inbox/{id}", inbox.InboxThreadHandler(deps)))
	mux.Handle("POST /inbox/{id}/send", m.wrap("/inbox/{id}/send", inbox.InboxSendHandler(deps)))
	mux.Handle("POST /inbox/{id}/draft", m.wrap("/inbox/{id}/draft", inbox.InboxDraftHandler(deps)))
	mux.Handle("POST /inbox/{id}/teach", m.wrap("/inbox/{id}/teach", inbox.InboxTeachHandler(deps)))
}
