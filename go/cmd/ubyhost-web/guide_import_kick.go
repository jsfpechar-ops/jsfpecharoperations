package main

// After a host submits a Booking.com, Airbnb or public-page guide import,
// immediately kick one guideimport.Job.Run pass in the background instead of
// waiting up to 60 minutes for the hourly fallback scheduler. A shared mutex
// serialises against the scheduled job, and a pending flag ensures a second
// submission arriving mid-run triggers one more pass right away.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/anthropic"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/guideimport"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

const guideImportKickTimeout = 4 * time.Minute

var (
	guideImportRunMu   sync.Mutex
	guideImportStateMu sync.Mutex
	guideImportActive  bool
	guideImportPending bool
	// guideImportKickPass is replaced in tests.
	guideImportKickPass = runGuideImportKickPass
)

func init() {
	registerRoutes(func(_ *http.ServeMux, _ *metrics, pool *pgxpool.Pool) {
		ai.SetGuideImportKick(func() { guideImportKick(pool) })
	})
}

// guideImportKick returns at once and runs guideimport.Job.Run in a background
// goroutine. If a pass is already running, it records a pending rerun so the
// active goroutine drains newly queued rows before exiting.
func guideImportKick(pool *pgxpool.Pool) {
	if pool == nil || guideimport.ConfigFromEnv(os.LookupEnv).Token == "" {
		return
	}
	guideImportStateMu.Lock()
	guideImportPending = true
	if guideImportActive {
		guideImportStateMu.Unlock()
		return
	}
	guideImportActive = true
	guideImportStateMu.Unlock()
	go func() {
		for {
			guideImportStateMu.Lock()
			if !guideImportPending {
				guideImportActive = false
				guideImportStateMu.Unlock()
				return
			}
			guideImportPending = false
			guideImportStateMu.Unlock()

			guideImportRunMu.Lock()
			ctx, cancel := context.WithTimeout(context.Background(), guideImportKickTimeout)
			_, err := guideImportKickPass(ctx, pool)
			cancel()
			guideImportRunMu.Unlock()
			if err != nil {
				slog.Warn("guide import kick failed", "err", err)
			}
		}
	}()
}

func runGuideImportKickPass(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	svc := anthropic.NewService(pool, anthropic.ConfigFromEnv(os.LookupEnv))
	job := guideimport.New(pool, guideimport.ConfigFromEnv(os.LookupEnv), svc)
	return job.Run(ctx)
}
