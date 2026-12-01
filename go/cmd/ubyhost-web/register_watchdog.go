package main

// In-process deadline and queue-stall watchdog (plan T4).
// Runs independently of the job queue via registerBackground and exposes
// Prometheus gauges at GET /watchdog/metrics for Grafana Cloud scraping.

import (
	"context"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/watchdog"
)

var globalWatchdog = &watchdog.Monitor{
	Cfg:       watchdog.ConfigFromEnv(os.Getenv),
	LookupEnv: os.LookupEnv,
	Getenv:    os.Getenv,
}

func init() {
	registerBackground("deadline_watchdog", deadlineWatchdogTask)
	registerRoutes(registerWatchdogMetrics)
}

func deadlineWatchdogTask(pool *pgxpool.Pool) (func(context.Context), error) {
	cfg := watchdog.ConfigFromEnv(os.Getenv)
	globalWatchdog.Cfg = cfg
	globalWatchdog.Pool = pool
	if !cfg.Enabled || pool == nil {
		return nil, nil
	}
	return globalWatchdog.Run, nil
}

func registerWatchdogMetrics(mux *http.ServeMux, m *metrics, _ *pgxpool.Pool) {
	mux.Handle("GET /watchdog/metrics", m.wrap("/watchdog/metrics", globalWatchdog.ServeMetrics))
}
