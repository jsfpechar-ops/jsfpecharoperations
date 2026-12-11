package inbox

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

// LoginFunc resolves the signed-in host. It returns (nil, nil) after writing a redirect.
type LoginFunc func(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error)

// CSRFCheck validates the _csrf form field. It writes the rejection itself and returns false.
type CSRFCheck func(w http.ResponseWriter, r *http.Request, at time.Time) bool

// RenderFunc renders the inbox page. Tests replace it to inspect the data.
type RenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData) error

// SettingsRenderFunc renders the inbox settings page. Tests replace it to inspect data.
type SettingsRenderFunc func(w http.ResponseWriter, r *http.Request, h *session.Host, data settingsPageData) error

// StayLoaderFunc loads live non-PII stay & compliance details for a thread.
type StayLoaderFunc func(ctx context.Context, ownerID int64, t Thread, now time.Time) (StayDetails, error)

// ThreadSender sends one message to an OTA thread. pms.Provider satisfies it.
type ThreadSender interface {
	SendThreadMessage(ctx context.Context, threadID, body string) error
}

// Draft is a regenerated Leon answer for one thread.
type Draft struct {
	Body    string
	Kind    string
	Sources []string
}

// Drafter asks Leon for a new answer. A nil Drafter makes regeneration unavailable.
type Drafter interface {
	Draft(ctx context.Context, ownerID int64, t Thread, msgs []Message) (Draft, error)
}

// InboxDeps wires the inbox routes. Nil optional fields fall back to production code.
type InboxDeps struct {
	Pool           *pgxpool.Pool
	Getenv         func(string) string
	Now            func() time.Time
	Login          LoginFunc
	CSRF           CSRFCheck
	Store          InboxStore
	Sender         ThreadSender
	Drafter        Drafter
	Broker         *Broker
	Simulator      GuestSimulator
	GuideImport    GuideListingImporter
	StayLoader     StayLoaderFunc
	Render         RenderFunc
	RenderSettings SettingsRenderFunc
}

func (d InboxDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d InboxDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

func (d InboxDeps) store() InboxStore {
	if d.Store != nil {
		return d.Store
	}
	return &PGStore{Pool: d.Pool}
}

func (d InboxDeps) loadStay(ctx context.Context, ownerID int64, t Thread, at time.Time) (StayDetails, error) {
	if d.StayLoader != nil {
		return d.StayLoader(ctx, ownerID, t, at)
	}
	return LoadStayDetails(ctx, d.Pool, d.getenv("UBYHOST_PUBLIC_BASE_URL"), d.getenv, ownerID, t, at)
}

func (d InboxDeps) loginHost(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, error) {
	if d.Login != nil {
		return d.Login(w, r, at)
	}
	return hostweb.Login(w, r, d.Pool, d.getenv, at)
}

func (d InboxDeps) csrfOK(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	return hostweb.CSRF(w, r, d.getenv, at)
}

// scope runs the login and capability checks. Every route needs HasInbox;
// anyone without it gets a plain 404, so the feature is not revealed.
func (d InboxDeps) scope(w http.ResponseWriter, r *http.Request, at time.Time) (*session.Host, bool) {
	h, err := d.loginHost(w, r, at)
	if err != nil {
		log.Printf("inbox login: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	if h == nil {
		return nil, false
	}
	var plan, status, trialEndsAt string
	if b := h.WorkspaceBilling; b != nil && b.Loaded {
		plan, status, trialEndsAt = b.Plan, b.Status, b.TrialEndsAt
	}
	if caps := billing.ResolveCapabilitiesAt(plan, status, trialEndsAt, h.Workspace.Username, at, d.getenv); !caps.HasInbox {
		http.NotFound(w, r)
		return nil, false
	}
	if !team.Can(h.RoleOrOwner(), team.PermInboxWrite) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil, false
	}
	return h, true
}

// threadID parses the {id} path value. A malformed id is a 404, like a missing one.
func threadID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (d InboxDeps) loadThreadForHost(w http.ResponseWriter, r *http.Request, h *session.Host, id int64) (Thread, bool) {
	t, ok := d.loadThread(w, r, h.Workspace.ID, id)
	if !ok {
		return Thread{}, false
	}
	if len(h.AllowedApartmentIDs) > 0 && (t.ApartmentID == nil || !h.CanAccessApartment(*t.ApartmentID)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return Thread{}, false
	}
	return t, true
}

func filterThreadsForHost(threads []Thread, h *session.Host) []Thread {
	if len(h.AllowedApartmentIDs) == 0 {
		return threads
	}
	out := make([]Thread, 0, len(threads))
	for _, t := range threads {
		if t.ApartmentID != nil && h.CanAccessApartment(*t.ApartmentID) {
			out = append(out, t)
		}
	}
	return out
}

// loadThread returns the thread only when it belongs to owner. Any other case is a 404.
func (d InboxDeps) loadThread(w http.ResponseWriter, r *http.Request, owner, id int64) (Thread, bool) {
	t, err := d.store().GetThread(r.Context(), owner, id)
	if errors.Is(err, ErrThreadNotFound) {
		http.NotFound(w, r)
		return Thread{}, false
	}
	if err != nil {
		log.Printf("inbox thread: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return Thread{}, false
	}
	return t, true
}

func threadApartmentID(t Thread) int64 {
	if t.ApartmentID == nil {
		return 0
	}
	return *t.ApartmentID
}

func (d InboxDeps) publish(ctx context.Context, ownerID, tid, aptID int64, kind string) {
	if d.Broker == nil {
		return
	}
	unread := 0
	if counter, ok := d.store().(UnreadCounter); ok {
		if n, err := counter.CountUnread(ctx, ownerID); err == nil {
			unread = n
		}
	}
	d.Broker.Publish(ownerID, Event{Type: kind, ThreadID: tid, ApartmentID: aptID, Unread: unread})
}

func (d InboxDeps) respond(w http.ResponseWriter, r *http.Request, h *session.Host, data pageData, at time.Time) {
	data.SimulateGuest = d.simulateGuestEnabled()
	var err error
	if d.Render != nil {
		err = d.Render(w, r, h, data)
	} else {
		page := layout.Page{
			Title:    inboxCatalog.T(hostweb.Lang(r), "inbox.title", nil),
			Nav:      "inbox",
			BodyKind: "list",
			V2:       true,
		}
		if data.Active == nil {
			page.Section = "inbox"
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, inboxTemplates, "inbox", data)
	}
	if err != nil {
		log.Printf("inbox render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

func (d InboxDeps) respondSettings(w http.ResponseWriter, r *http.Request, h *session.Host, data settingsPageData, at time.Time) {
	var err error
	if d.RenderSettings != nil {
		err = d.RenderSettings(w, r, h, data)
	} else {
		page := layout.Page{
			Title:    inboxCatalog.T(hostweb.Lang(r), "inbox.settings.title", nil),
			Nav:      "inbox",
			BodyKind: "settings",
			V2:       true,
		}
		err = layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, inboxTemplates, "inbox_settings", data)
	}
	if err != nil {
		log.Printf("inbox settings render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}
