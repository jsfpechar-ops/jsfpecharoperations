package main

// Host UI for outbound signed webhooks (/settings/webhooks).

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/webhooks"
)

func init() { registerRoutes(registerWebWebhooks) }

func registerWebWebhooks(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	deps := webhooks.SettingsDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
		Store:  webhooks.PGStore{Pool: pool, Getenv: os.Getenv},
	}
	mux.Handle("GET /settings/webhooks", m.wrap("/settings/webhooks", webhooks.SettingsPageHandler(deps)))
	mux.Handle("POST /settings/webhooks", m.wrap("/settings/webhooks", webhooks.SettingsActionHandler(deps)))
}
