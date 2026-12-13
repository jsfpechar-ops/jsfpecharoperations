package main

// Self-serve Channels page per apartment: the Channex headless iFrame and a manual feed sync.
// Every route checks the PMS capability and apartment ownership inside pmsweb.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/envguard"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/mockchannex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmsweb"
)

func init() {
	registerRoutes(registerWebPMSChannelsRoutes)
}

func registerWebPMSChannelsRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	store := &pms.PGStore{Pool: pool}
	client := newPMSProvider(os.Getenv)
	feed := &pms.BookingIngestor{
		Provider:     client,
		Resolver:     store,
		Writer:       store,
		Exceptions:   store,
		ProviderName: pmsProviderName,
		Now:          time.Now,
	}
	deps := pmsweb.ChannelsDeps{
		Pool:     pool,
		Getenv:   os.Getenv,
		Now:      time.Now,
		Store:    store,
		Provider: client,
		Feed:     feed,
	}
	if envguard.ChannexMockActive(os.Getenv) {
		seeder := mockChannexSeeder{
			pool:       pool,
			mock:       sharedMockChannex(),
			store:      store,
			inboxStore: inbox.PGStore{Pool: pool},
			feed:       feed,
			reviewSvc:  newPMSReviewService(pool),
			now:        time.Now,
		}
		deps.FrameBase = mockchannex.FrameBase
		deps.OnConnected = seeder.onConnected
	}
	const base = "/apartments/{id}/channels"
	mux.Handle("GET "+base, m.wrap(base, pmsweb.ChannelsPageHandler(deps)))
	mux.Handle("GET /channels", m.wrap("/channels", ultraOnly(pmsweb.ChannelsHubHandler())))
	mux.Handle("POST "+base+"/connect", m.wrap(base+"/connect", pmsweb.ChannelsConnectHandler(deps)))
	mux.Handle("POST "+base+"/sync", m.wrap(base+"/sync", pmsweb.ChannelsSyncHandler(deps)))
}

// ultraOnly answers 404 while UbyHost Ultra is dark (UBYHOST_ULTRA_ENABLED unset or 0).
func ultraOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !billing.UltraEnabled(os.Getenv) {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}
}
