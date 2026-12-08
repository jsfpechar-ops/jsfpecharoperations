package main

// Channex PMS wiring: the signed webhook route and the background worker that
// drains ARI pushes and polls the booking feed. Dormant unless UBYHOST_PMS_ENABLED=1.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
)

const (
	pmsProviderName   = "channex"
	pmsDefaultBaseURL = "https://staging.channex.io"
	pmsARIInterval    = 5 * time.Second
	pmsFeedInterval   = 15 * time.Minute
	pmsARIPerMinute   = 20
)

// pmsWake lets a webhook ask the worker to poll the booking feed now, without blocking the request.
var pmsWake = make(chan struct{}, 1)

func init() {
	registerRoutes(registerPMSRoutes)
	registerBackground("pms_worker", pmsWorkerTask)
}

func registerPMSRoutes(mux *http.ServeMux, m *metrics, _ *pgxpool.Pool) {
	h := &pms.WebhookHandler{
		Secret:          os.Getenv("CHANNEX_WEBHOOK_SECRET"),
		OwnUserID:       os.Getenv("CHANNEX_USER_ID"),
		SignatureHeader: pms.ChannexSignatureHeader,
		TimestampHeader: pms.ChannexTimestampHeader,
		Enabled:         func() bool { return billing.PMSEnabled(os.Getenv) },
		Now:             time.Now,
		Verify:          channex.VerifyChannexHMAC,
		Parse:           channex.ParseWebhookEvent,
		Enqueue: func(_ context.Context, _ pms.WebhookEvent) error {
			select {
			case pmsWake <- struct{}{}:
			default:
			}
			return nil
		},
	}
	mux.Handle("/webhooks/channex", m.wrap("/webhooks/channex", h.ServeHTTP))
}

func pmsWorkerTask(pool *pgxpool.Pool) (func(context.Context), error) {
	apiKey := os.Getenv("CHANNEX_API_KEY")
	if !billing.PMSEnabled(os.Getenv) || pool == nil || apiKey == "" {
		return nil, nil
	}
	baseURL := os.Getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	store := &pms.PGStore{Pool: pool}
	client := &channex.Client{BaseURL: baseURL, APIKey: apiKey}
	ari := &pms.ARIWorker{
		Queue:      store,
		Pusher:     client,
		Exceptions: store,
		Limiter:    pms.NewRateLimiter(pmsARIPerMinute, time.Minute),
		Now:        time.Now,
	}
	ingest := &pms.BookingIngestor{
		Provider:     client,
		Resolver:     store,
		Writer:       store,
		Exceptions:   store,
		ProviderName: pmsProviderName,
		Now:          time.Now,
	}
	return func(ctx context.Context) {
		ariTick := time.NewTicker(pmsARIInterval)
		feedTick := time.NewTicker(pmsFeedInterval)
		defer ariTick.Stop()
		defer feedTick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ariTick.C:
				if err := ari.Drain(ctx); err != nil {
					slog.Error("pms ari drain failed", "error", err)
				}
			case <-feedTick.C:
				pollPMSFeed(ctx, ingest)
			case <-pmsWake:
				pollPMSFeed(ctx, ingest)
			}
		}
	}, nil
}

func pollPMSFeed(ctx context.Context, ingest *pms.BookingIngestor) {
	acked, failed, err := ingest.PollUnackedFeed(ctx)
	if err != nil {
		slog.Error("pms booking feed poll failed", "error", err)
		return
	}
	if failed > 0 {
		slog.Warn("pms booking feed had failures", "acked", acked, "failed", failed)
	}
}
