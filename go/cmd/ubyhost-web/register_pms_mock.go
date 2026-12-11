package main

// Staging-only Channex mock wiring. Every entry point is gated by envguard.ChannexMockActive,
// so UBYHOST_CHANNEX_MODE=mock never reaches production (startup refuses it first).

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/envguard"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/mockchannex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmscal"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/reviews"
)

// pmsClient is the Channex surface the PMS workers and web handlers use. Both the real
// client and the staging mock satisfy it.
type pmsClient interface {
	pms.Provider
	pms.DoctorReadbackProvider
	pms.BookingMessageSender
}

const leonDraftKind = "answer"

var sharedMockChannex = sync.OnceValue(func() *mockchannex.Client {
	return mockchannex.New(time.Now)
})

func init() {
	registerRoutes(registerPMSMockRoutes)
}

func registerPMSMockRoutes(mux *http.ServeMux, m *metrics, _ *pgxpool.Pool) {
	if !envguard.ChannexMockActive(os.Getenv) {
		return
	}
	path := mockchannex.FrameBase + "/auth/exchange"
	mux.Handle("GET "+path, m.wrap(path, mockchannex.FrameHandler().ServeHTTP))
}

// newPMSProvider returns the real Channex client, or the process-wide mock when
// UBYHOST_CHANNEX_MODE=mock passes envguard. Every route shares one mock instance so
// seeded data and live reads agree.
func newPMSProvider(getenv func(string) string) pmsClient {
	if envguard.ChannexMockActive(getenv) {
		return sharedMockChannex()
	}
	baseURL := getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	return &channex.Client{BaseURL: baseURL, APIKey: getenv("CHANNEX_API_KEY")}
}

func newPMSAutoDrafter(pool *pgxpool.Pool, inboxStore inbox.PGStore, sender inbox.ThreadSender) *inbox.AutoDrafter {
	gw := aigateway.New(pool, aigateway.ConfigFromEnv(os.LookupEnv))
	return &inbox.AutoDrafter{
		Store:          &inboxStore,
		Drafter:        inbox.GatewayDrafter{GW: gw, Pool: pool, Getenv: os.Getenv, Now: time.Now},
		Sender:         sender,
		SecondVerifier: inbox.SecondModelVerifier(gw),
		Broker:         sharedInboxBroker,
		Now:            time.Now,
	}
}

func newPMSReviewService(pool *pgxpool.Pool) reviews.Service {
	return reviews.Service{
		Store: reviews.PGStore{Pool: pool},
		Raise: func(ctx context.Context, in exceptions.RaiseInput, at time.Time) (int64, error) {
			return exceptions.Raise(ctx, pool, in, at)
		},
	}
}

// mockChannexSeeder loads the staging demo for one freshly connected apartment through the
// same ingestion paths the live worker uses. Every step is idempotent.
type mockChannexSeeder struct {
	pool       *pgxpool.Pool
	mock       *mockchannex.Client
	store      *pms.PGStore
	inboxStore inbox.PGStore
	feed       *pms.BookingIngestor
	reviewSvc  reviews.Service
	now        func() time.Time
}

func (s mockChannexSeeder) onConnected(ctx context.Context, ownerID, apartmentID int64, pm pms.PropertyMapRecord) {
	if err := s.seed(ctx, ownerID, apartmentID, pm); err != nil {
		slog.Warn("mock channex seed failed", "apartment_id", apartmentID, "error", err)
	}
}

func (s mockChannexSeeder) seed(ctx context.Context, ownerID, apartmentID int64, pm pms.PropertyMapRecord) error {
	at := s.now().UTC()
	s.mock.SeedProperty(pm.ExternalPropertyID, pm.ExternalRoomTypeID, pm.ExternalRatePlanID, at)

	calendar := pmscal.PGStore{Pool: s.pool}
	nights := mockchannex.NightRates(at, 60)
	win, err := calendar.LoadWindow(ctx, ownerID, apartmentID, nights[0].Date, nights[len(nights)-1].Date)
	if err != nil {
		return fmt.Errorf("load calendar window: %w", err)
	}
	rows := make([]pmscal.DayRow, 0, len(nights))
	for _, n := range nights {
		rows = append(rows, pmscal.DayRow{Date: n.Date, State: pmscal.DayState{Availability: 1, PriceMinor: n.PriceMinor, MinStay: n.MinStay}})
	}
	if err := calendar.SeedCalendarDays(ctx, ownerID, apartmentID, win.RatePlanID, rows, at.Format(time.RFC3339)); err != nil {
		return fmt.Errorf("seed calendar days: %w", err)
	}

	if _, failed, err := s.feed.PollUnackedFeed(ctx); err != nil || failed > 0 {
		slog.Warn("mock channex booking seed incomplete", "failed", failed, "error", err)
	}
	ev := pms.WebhookEvent{PropertyID: pm.ExternalPropertyID}
	ev.Event = "message"
	if err := syncPMSMessages(ctx, ev, s.store, s.mock, s.inboxStore, nil); err != nil {
		return fmt.Errorf("seed messages: %w", err)
	}
	ev.Event = "review"
	if err := syncPMSReviews(ctx, ev, s.store, s.mock, s.reviewSvc); err != nil {
		return fmt.Errorf("seed reviews: %w", err)
	}
	if err := s.seedLeonDrafts(ctx, ownerID); err != nil {
		return err
	}
	// Mark the property map as freshly synced so the Live Sync Health pills
	// (Rezervace, Ceny a data, Chat hostů, Recenze) read green on /apartments,
	// /apartments/{id} and /apartments/{id}/channels right after the staging
	// Connect finishes. The real worker writes last_sync_at on every push; the
	// mock mirrors that behaviour in one deterministic stamp after each seed.
	stamp := at.Format(time.RFC3339)
	if _, err := s.pool.Exec(ctx, `UPDATE pms_property_map
		SET last_sync_at = $4, updated_at = $4
		WHERE owner_user_id = $1 AND apartment_id = $2 AND provider = $3`,
		ownerID, apartmentID, pmsProviderName, stamp); err != nil {
		return fmt.Errorf("mark mock property map synced: %w", err)
	}
	return nil
}

// seedLeonDrafts stores one canned Leon answer per seeded guest question that has no draft yet.
func (s mockChannexSeeder) seedLeonDrafts(ctx context.Context, ownerID int64) error {
	threads, err := s.inboxStore.ListThreads(ctx, ownerID, "")
	if err != nil {
		return err
	}
	for _, t := range threads {
		if t.Provider != pmsProviderName || !strings.HasPrefix(t.ExternalID, mockchannex.ThreadIDPrefix) {
			continue
		}
		body, ok := mockchannex.LeonDraftFor(t.ExternalID)
		if !ok {
			continue
		}
		msgs, err := s.inboxStore.ListMessages(ctx, ownerID, t.ID)
		if err != nil {
			return err
		}
		if hasDraftMessage(msgs) {
			continue
		}
		if _, err := s.inboxStore.InsertDraft(ctx, ownerID, t.ID, body, leonDraftKind, "[]", s.now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

func hasDraftMessage(msgs []inbox.Message) bool {
	for _, m := range msgs {
		if m.State == "draft" {
			return true
		}
	}
	return false
}

// mockGuestSimulator implements inbox.GuestSimulator for the staging button. It injects a
// guest message into the mock thread, then runs the live message sync and Leon's autopilot.
type mockGuestSimulator struct {
	store      *pms.PGStore
	mock       *mockchannex.Client
	inboxStore inbox.PGStore
	autoDraft  *inbox.AutoDrafter
}

func (s mockGuestSimulator) SimulateGuestMessage(ctx context.Context, ownerID, threadID int64, body string) error {
	thr, err := s.inboxStore.GetThread(ctx, ownerID, threadID)
	if err != nil {
		return err
	}
	if thr.Provider != pmsProviderName || thr.ApartmentID == nil || thr.ExternalID == "" {
		return pms.ErrNotFound
	}
	pm, err := s.store.GetPropertyMap(ctx, ownerID, *thr.ApartmentID, pmsProviderName)
	if err != nil {
		return err
	}
	if _, err := s.mock.InjectGuestMessage(thr.ExternalID, body); err != nil {
		return err
	}
	ev := pms.WebhookEvent{Event: "message", PropertyID: pm.ExternalPropertyID, MessageThreadID: thr.ExternalID}
	return syncPMSMessages(ctx, ev, s.store, s.mock, s.inboxStore, s.autoDraft)
}
