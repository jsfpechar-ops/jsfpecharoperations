package main

// Channex PMS wiring: signed webhook route + background worker draining ARI
// pushes, polling the booking feed, and ingesting message & review webhooks.
// Dormant unless UBYHOST_PMS_ENABLED=1.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/reviews"
)

const (
	pmsProviderName   = "channex"
	pmsDefaultBaseURL = "https://staging.channex.io"
	pmsARIInterval    = 5 * time.Second
	pmsFeedInterval   = 15 * time.Minute
	pmsARIPerMinute   = 20
)

// pmsEvents queues verified webhook events for async processing without blocking HTTP 200 acks.
var pmsEvents = make(chan pms.WebhookEvent, 64)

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
		Enqueue: func(_ context.Context, ev pms.WebhookEvent) error {
			select {
			case pmsEvents <- ev:
			default:
				slog.Warn("pms webhook queue full, falling back to next poll", "event", ev.Event)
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
	inboxStore := inbox.PGStore{Pool: pool}
	reviewSvc := reviews.Service{
		Store: reviews.PGStore{Pool: pool},
		Raise: func(ctx context.Context, in exceptions.RaiseInput, at time.Time) (int64, error) {
			return exceptions.Raise(ctx, pool, in, at)
		},
	}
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
			case ev := <-pmsEvents:
				handlePMSWebhookEvent(ctx, ev, store, client, ingest, inboxStore, reviewSvc)
			}
		}
	}, nil
}

func handlePMSWebhookEvent(
	ctx context.Context,
	ev pms.WebhookEvent,
	store *pms.PGStore,
	client *channex.Client,
	ingest *pms.BookingIngestor,
	inboxStore inbox.PGStore,
	reviewSvc reviews.Service,
) {
	switch ev.Event {
	case "message", "message_thread_booking_assigned":
		syncPMSMessages(ctx, ev, store, client, inboxStore)
	case "review", "updated_review":
		syncPMSReviews(ctx, ev, store, client, reviewSvc)
	default:
		pollPMSFeed(ctx, ingest)
	}
}

func syncPMSMessages(ctx context.Context, ev pms.WebhookEvent, store *pms.PGStore, client *channex.Client, inboxStore inbox.PGStore) {
	if ev.PropertyID == "" {
		return
	}
	pm, err := store.GetPropertyMapByExternal(ctx, pmsProviderName, ev.PropertyID)
	if err != nil || pm.ApartmentID == 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	aptID := pm.ApartmentID
	if ev.Event == "message_thread_booking_assigned" && ev.MessageThreadID != "" && ev.BookingID != "" {
		_, _ = inboxStore.LinkByExternalBooking(ctx, pm.OwnerUserID, pmsProviderName, ev.MessageThreadID, ev.BookingID, now)
	}
	threads, err := client.ListMessageThreads(ctx, ev.PropertyID)
	if err != nil {
		slog.Warn("pms message sync list failed", "property_id", ev.PropertyID, "error", err)
		return
	}
	for _, t := range threads {
		if ev.MessageThreadID != "" && t.ID != ev.MessageThreadID {
			continue
		}
		msgs, err := client.ListThreadMessages(ctx, t.ID)
		if err != nil {
			continue
		}
		if _, err := inboxStore.UpsertFromProvider(ctx, pm.OwnerUserID, &aptID, pmsProviderName, t, msgs, now); err != nil {
			slog.Warn("pms message upsert failed", "thread_id", t.ID, "error", err)
		}
	}
}

func syncPMSReviews(ctx context.Context, ev pms.WebhookEvent, store *pms.PGStore, client *channex.Client, reviewSvc reviews.Service) {
	if ev.PropertyID == "" {
		return
	}
	pm, err := store.GetPropertyMapByExternal(ctx, pmsProviderName, ev.PropertyID)
	if err != nil || pm.ApartmentID == 0 {
		return
	}
	revs, err := client.ListReviews(ctx, ev.PropertyID)
	if err != nil {
		slog.Warn("pms review sync list failed", "property_id", ev.PropertyID, "error", err)
		return
	}
	aptID := pm.ApartmentID
	at := time.Now().UTC()
	now := at.Format(time.RFC3339)
	for _, r := range revs {
		scale := 10.0
		if strings.EqualFold(r.OTAName, "airbnb") {
			scale = 5.0
		}
		_, err := reviewSvc.UpsertReview(ctx, reviews.ReviewInput{
			OwnerUserID:  pm.OwnerUserID,
			ApartmentID:  &aptID,
			Provider:     pmsProviderName,
			ExternalID:   r.ID,
			OTAName:      r.OTAName,
			OverallScore: float64(r.Score),
			ScoreScale:   scale,
			Content:      r.Comment,
			ReceivedAt:   now,
		}, at)
		if err != nil {
			slog.Warn("pms review upsert failed", "review_id", r.ID, "error", err)
		}
	}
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
