package main

// Morning brief: the host opt-in page (/settings/morning-brief) and the daily
// background job that queues each opted-in owner's brief into email_outbox.
// The job runs only when UBYHOST_MORNING_BRIEF_ENABLED is set.

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/briefing"
)

func init() {
	registerRoutes(registerMorningBrief)
	registerBackground("morning_brief", morningBriefTask)
}

func registerMorningBrief(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	deps := briefing.SettingsDeps{Pool: pool, Getenv: os.Getenv, Now: time.Now}
	mux.Handle("GET /settings/morning-brief", m.wrap("/settings/morning-brief", briefing.SettingsPageHandler(deps)))
	mux.Handle("POST /settings/morning-brief", m.wrap("/settings/morning-brief", briefing.SettingsActionHandler(deps)))
}

func morningBriefTask(pool *pgxpool.Pool) (func(context.Context), error) {
	if !briefing.EnabledFromEnv(os.Getenv) || killSwitch(os.Getenv) {
		return nil, nil
	}
	w := briefing.Worker{
		Pool:       pool,
		AppBaseURL: os.Getenv("UBYHOST_PUBLIC_BASE_URL"),
		Now:        time.Now,
	}
	return w.Run, nil
}
