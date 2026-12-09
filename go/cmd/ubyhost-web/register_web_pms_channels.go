package main

// Self-serve Channels page per apartment: the Channex headless iFrame and a manual feed sync.
// Every route checks the PMS capability and apartment ownership inside pmsweb.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmsweb"
)

func init() {
	registerRoutes(registerWebPMSChannelsRoutes)
}

func registerWebPMSChannelsRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	baseURL := os.Getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	store := &pms.PGStore{Pool: pool}
	client := &channex.Client{BaseURL: baseURL, APIKey: os.Getenv("CHANNEX_API_KEY")}
	deps := pmsweb.ChannelsDeps{
		Pool:     pool,
		Getenv:   os.Getenv,
		Now:      time.Now,
		Store:    store,
		Provider: client,
		Feed: &pms.BookingIngestor{
			Provider:     client,
			Resolver:     store,
			Writer:       store,
			Exceptions:   store,
			ProviderName: pmsProviderName,
			Now:          time.Now,
		},
	}
	const base = "/apartments/{id}/channels"
	mux.Handle("GET "+base, m.wrap(base, pmsweb.ChannelsPageHandler(deps)))
	mux.Handle("GET /channels", m.wrap("/channels", pmsweb.ChannelsHubHandler(deps)))
	mux.Handle("POST "+base+"/connect", m.wrap(base+"/connect", pmsweb.ChannelsConnectHandler(deps)))
	mux.Handle("POST "+base+"/sync", m.wrap(base+"/sync", pmsweb.ChannelsSyncHandler(deps)))
	mux.Handle("POST /apartments/{id}/autoprice", m.wrap("/apartments/{id}/autoprice", pmsweb.AutopriceConfigSaveHandler(pmsweb.AutopriceConfigDeps{
		Channels: deps,
		Store:    pmsweb.PGAutopriceConfigStore{Pool: pool},
	})))
}
