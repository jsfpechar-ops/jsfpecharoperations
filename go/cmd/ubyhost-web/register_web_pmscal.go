package main

// Ultra calendar and canonical ARI editor (brief 2138). Mounted only for accounts
// whose billing capabilities include HasARI; every other account gets a 404.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmscal"
)

func init() {
	registerRoutes(registerPMSCalRoutes)
}

func registerPMSCalRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	deps := pmscal.CalendarDeps{Pool: pool, Getenv: os.Getenv, Now: time.Now}
	mux.Handle("GET /calendar", m.wrap("/calendar", pmscal.CalendarPageHandler(deps)))
	mux.Handle("POST /calendar/ari", m.wrap("/calendar/ari", pmscal.ARISaveHandler(deps)))
}
