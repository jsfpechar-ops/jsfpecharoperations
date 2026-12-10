package main

// Channex PMS wiring: signed durable webhook intake + background worker
// draining ARI pushes, durable pms_webhook_inbox events, booking feed polls,
// automated OTA guest check-in journey messages, async Leon auto-drafting, and
// periodic message/review reconciliation. Dormant unless UBYHOST_PMS_ENABLED=1.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/reviews"
)

const (
	pmsProviderName      = "channex"
	pmsDefaultBaseURL    = "https://staging.channex.io"
	pmsARIInterval       = 5 * time.Second
	pmsJourneyInterval   = 5 * time.Minute
	pmsFeedInterval      = 15 * time.Minute
	pmsReconcileInterval = 30 * time.Minute
	pmsDriftInterval     = 1 * time.Hour
	pmsARIPerMinute      = 20
)

// pmsEvents signals the worker immediately after durable DB persistence (or in pool-less tests).
var pmsEvents = make(chan pms.WebhookEvent, 64)

func init() {
	registerRoutes(registerPMSRoutes)
	registerBackground("pms_worker", pmsWorkerTask)
}

func registerPMSRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	var store *pms.PGStore
	if pool != nil {
		store = &pms.PGStore{Pool: pool}
	}
	h := &pms.WebhookHandler{
		Secret:          os.Getenv("CHANNEX_WEBHOOK_SECRET"),
		OwnUserID:       os.Getenv("CHANNEX_USER_ID"),
		SignatureHeader: pms.ChannexSignatureHeader,
		TimestampHeader: pms.ChannexTimestampHeader,
		Enabled:         func() bool { return billing.PMSEnabled(os.Getenv) },
		Now:             time.Now,
		Verify:          channex.VerifyChannexHMAC,
		Parse:           channex.ParseWebhookEvent,
		Enqueue: func(ctx context.Context, ev pms.WebhookEvent) error {
			// Persist durably BEFORE returning HTTP 200 so restarts or full
			// channels never silently lose booking/message/review webhooks.
			if store != nil {
				if err := store.EnqueueWebhookEvent(ctx, pmsProviderName, ev, time.Now()); err != nil {
					return err
				}
			}
			select {
			case pmsEvents <- ev:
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
	inboxStore := inbox.PGStore{Pool: pool}
	gw := aigateway.New(pool, aigateway.ConfigFromEnv(os.LookupEnv))
	autoDraft := &inbox.AutoDrafter{
		Store:          &inboxStore,
		Drafter:        inbox.GatewayDrafter{GW: gw, Pool: pool, Getenv: os.Getenv, Now: time.Now},
		Sender:         client,
		SecondVerifier: inbox.SecondModelVerifier(gw),
		Broker:         sharedInboxBroker,
		Now:            time.Now,
	}
	journey := &pms.JourneyRunner{
		Pool:           pool,
		Sender:         client,
		ProviderName:   pmsProviderName,
		PublicBase:     os.Getenv("UBYHOST_PUBLIC_BASE_URL"),
		Now:            time.Now,
		ExpandedStages: false, // R12 release gate: enable only with per-property consent and stage-specific tests.
	}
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
		Unmapped:     store,
		ProviderName: pmsProviderName,
		Now:          time.Now,
	}
	return func(ctx context.Context) {
		if moved, err := store.RelocateOrphanedOutboxRows(ctx); err != nil {
			slog.Error("pms ari orphan relocation failed", "error", err)
		} else if moved > 0 {
			slog.Info("pms ari orphan relocation", "moved", moved)
		}
		ariTick := time.NewTicker(pmsARIInterval)
		feedTick := time.NewTicker(pmsFeedInterval)
		defer ariTick.Stop()
		defer feedTick.Stop()

		journeyEvents := make(chan struct{}, 1)
		signalJourney := func() {
			select {
			case journeyEvents <- struct{}{}:
			default:
			}
		}

		// Run bulk non-urgent reconciliation (drift, message/review sync, journeys)
		// on a dedicated background goroutine so slow provider walks or journey
		// sends never stall booking webhook draining or revision ACKs.
		go func() {
			journeyTick := time.NewTicker(pmsJourneyInterval)
			recTick := time.NewTicker(pmsReconcileInterval)
			driftTick := time.NewTicker(pmsDriftInterval)
			defer journeyTick.Stop()
			defer recTick.Stop()
			defer driftTick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-journeyEvents:
					runPMSJourneys(ctx, journey)
				case <-journeyTick.C:
					runPMSJourneys(ctx, journey)
				case <-recTick.C:
					reconcilePMSMessagesAndReviews(ctx, store, client, inboxStore, autoDraft, reviewSvc)
				case <-driftTick.C:
					rep, err := pms.ReconcileARIDrift(ctx, pool, client, pmsProviderName, time.Now(), 30)
					if err != nil {
						slog.Warn("pms ari drift reconcile failed", "error", err)
					} else if rep.DriftedDays > 0 || rep.Errors > 0 {
						slog.Info("pms ari drift reconcile", "checked", rep.CheckedProperties, "drifted_days", rep.DriftedDays, "enqueued", rep.EnqueuedPushes, "errors", rep.Errors)
					}
				}
			}
		}()

		// Immediately drain any persisted webhooks left over across a restart.
		drainPMSWebhooks(ctx, store, client, ingest, inboxStore, autoDraft, signalJourney, reviewSvc)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ariTick.C:
				if err := ari.Drain(ctx); err != nil {
					slog.Error("pms ari drain failed", "error", err)
				}
				drainPMSWebhooks(ctx, store, client, ingest, inboxStore, autoDraft, signalJourney, reviewSvc)
			case <-feedTick.C:
				_ = pollPMSFeed(ctx, ingest)
				signalJourney()
			case <-pmsEvents:
				drainPMSWebhooks(ctx, store, client, ingest, inboxStore, autoDraft, signalJourney, reviewSvc)
			}
		}
	}, nil
}

func runPMSJourneys(ctx context.Context, journey *pms.JourneyRunner) {
	if journey == nil {
		return
	}
	sent, failed, err := journey.ProcessPendingJourneys(ctx)
	if err != nil {
		slog.Warn("pms journey sweep failed", "error", err)
		return
	}
	if sent > 0 || failed > 0 {
		slog.Info("pms journey sweep", "sent", sent, "failed", failed)
	}
}

func drainPMSWebhooks(
	ctx context.Context,
	store *pms.PGStore,
	client *channex.Client,
	ingest *pms.BookingIngestor,
	inboxStore inbox.PGStore,
	autoDraft *inbox.AutoDrafter,
	signalJourney func(),
	reviewSvc reviews.Service,
) {
	items, err := store.ClaimPendingWebhooks(ctx, time.Now(), 25)
	if err != nil {
		slog.Warn("pms webhook inbox claim failed", "error", err)
		return
	}
	for _, it := range items {
		var ev pms.WebhookEvent
		if err := json.Unmarshal([]byte(it.PayloadJSON), &ev); err != nil {
			_ = store.RetryOrFailWebhook(ctx, it.ID, it.LeaseToken, 8, "malformed_payload", time.Now())
			continue
		}
		if err := handlePMSWebhookEvent(ctx, ev, store, client, ingest, inboxStore, autoDraft, signalJourney, reviewSvc); err != nil {
			_ = store.RetryOrFailWebhook(ctx, it.ID, it.LeaseToken, it.Attempts+1, "processing_error", time.Now())
			continue
		}
		_ = store.MarkWebhookDone(ctx, it.ID, it.LeaseToken, time.Now())
	}
}

func handlePMSWebhookEvent(
	ctx context.Context,
	ev pms.WebhookEvent,
	store *pms.PGStore,
	client *channex.Client,
	ingest *pms.BookingIngestor,
	inboxStore inbox.PGStore,
	autoDraft *inbox.AutoDrafter,
	signalJourney func(),
	reviewSvc reviews.Service,
) error {
	switch ev.Event {
	case "message", "message_thread_booking_assigned":
		return syncPMSMessages(ctx, ev, store, client, inboxStore, autoDraft)
	case "review", "updated_review":
		return syncPMSReviews(ctx, ev, store, client, reviewSvc)
	case "ari":
		return nil
	default:
		if ev.ObjectID != "" && strings.HasPrefix(ev.Event, "booking") {
			rev, err := client.GetBookingRevision(ctx, ev.ObjectID)
			if err != nil {
				return err
			}
			if err := ingest.ProcessRevision(ctx, rev); err != nil {
				return err
			}
			if signalJourney != nil {
				signalJourney()
			}
			return nil
		}
		if err := pollPMSFeed(ctx, ingest); err != nil {
			return err
		}
		if signalJourney != nil {
			signalJourney()
		}
		return nil
	}
}

func reconcilePMSMessagesAndReviews(ctx context.Context, store *pms.PGStore, client *channex.Client, inboxStore inbox.PGStore, autoDraft *inbox.AutoDrafter, reviewSvc reviews.Service) {
	rows, err := store.Pool.Query(ctx, `SELECT external_property_id FROM pms_property_map WHERE provider = $1 AND status = 'active' AND chat_enabled = true`, pmsProviderName)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var propID string
		if rows.Scan(&propID) == nil && propID != "" {
			_ = syncPMSMessages(ctx, pms.WebhookEvent{Event: "message", PropertyID: propID}, store, client, inboxStore, autoDraft)
			_ = syncPMSReviews(ctx, pms.WebhookEvent{Event: "review", PropertyID: propID}, store, client, reviewSvc)
		}
	}
}

func syncPMSMessages(ctx context.Context, ev pms.WebhookEvent, store *pms.PGStore, client *channex.Client, inboxStore inbox.PGStore, autoDraft *inbox.AutoDrafter) error {
	if ev.PropertyID == "" {
		return nil
	}
	pm, err := store.GetPropertyMapByExternal(ctx, pmsProviderName, ev.PropertyID)
	if err != nil || pm.ApartmentID == 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	aptID := pm.ApartmentID
	if ev.Event == "message_thread_booking_assigned" && ev.MessageThreadID != "" && ev.BookingID != "" {
		_, _ = inboxStore.LinkByExternalBooking(ctx, pm.OwnerUserID, pmsProviderName, ev.MessageThreadID, ev.BookingID, now)
	}
	threads, err := client.ListMessageThreads(ctx, ev.PropertyID)
	if err != nil {
		slog.Warn("pms message sync list failed", "property_id", ev.PropertyID, "error", err)
		return err
	}
	for _, t := range threads {
		if ev.MessageThreadID != "" && t.ID != ev.MessageThreadID {
			continue
		}
		msgs, err := client.ListThreadMessages(ctx, t.ID)
		if err != nil {
			return err
		}
		tid, newGuestMsgs, err := inboxStore.UpsertFromProviderWithCount(ctx, pm.OwnerUserID, &aptID, pmsProviderName, t, msgs, now)
		if err != nil {
			slog.Warn("pms message upsert failed", "thread_id", t.ID, "error", err)
			return err
		}
		var eventAptID int64
		if thr, terr := inboxStore.GetThread(ctx, pm.OwnerUserID, tid); terr == nil && thr.ApartmentID != nil {
			eventAptID = *thr.ApartmentID
		}
		unread, _ := inboxStore.CountUnread(ctx, pm.OwnerUserID)
		sharedInboxBroker.Publish(pm.OwnerUserID, inbox.Event{
			Type:        "thread_updated",
			ThreadID:    tid,
			ApartmentID: eventAptID,
			Unread:      unread,
		})
		if newGuestMsgs > 0 && autoDraft != nil {
			autoDraft.TriggerAsync(ctx, pm.OwnerUserID, tid)
		}
	}
	return nil
}

func syncPMSReviews(ctx context.Context, ev pms.WebhookEvent, store *pms.PGStore, client *channex.Client, reviewSvc reviews.Service) error {
	if ev.PropertyID == "" {
		return nil
	}
	pm, err := store.GetPropertyMapByExternal(ctx, pmsProviderName, ev.PropertyID)
	if err != nil || pm.ApartmentID == 0 {
		return nil
	}
	revs, err := client.ListReviews(ctx, ev.PropertyID)
	if err != nil {
		slog.Warn("pms review sync list failed", "property_id", ev.PropertyID, "error", err)
		return err
	}
	aptID := pm.ApartmentID
	at := time.Now().UTC()
	now := at.Format(time.RFC3339)
	for _, r := range revs {
		// Channex normalizes overall_score onto a 10-point scale across Booking.com,
		// Airbnb, and Expedia.
		const scale = 10.0
		score := r.OverallScore
		if score == 0 && r.Score > 0 {
			score = float64(r.Score)
		}
		receivedAt := r.ReceivedAt
		if receivedAt == "" {
			receivedAt = now
		}
		_, err := reviewSvc.UpsertReview(ctx, reviews.ReviewInput{
			OwnerUserID:  pm.OwnerUserID,
			ApartmentID:  &aptID,
			Provider:     pmsProviderName,
			ExternalID:   r.ID,
			OTAName:      r.OTAName,
			OverallScore: score,
			ScoreScale:   scale,
			ReviewerName: r.ReviewerName,
			Content:      r.Comment,
			ReplyText:    r.Reply,
			IsReplied:    r.IsReplied,
			ReceivedAt:   receivedAt,
		}, at)
		if err != nil {
			slog.Warn("pms review upsert failed", "review_id", r.ID, "error", err)
			return err
		}
	}
	return nil
}

func pollPMSFeed(ctx context.Context, ingest *pms.BookingIngestor) error {
	acked, failed, err := ingest.PollUnackedFeed(ctx)
	if err != nil {
		slog.Error("pms booking feed poll failed", "error", err)
		return err
	}
	if failed > 0 {
		slog.Warn("pms booking feed had failures", "acked", acked, "failed", failed)
		return pms.ErrUpstream
	}
	return nil
}
