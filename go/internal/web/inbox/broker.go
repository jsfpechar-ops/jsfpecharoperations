package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

// Event is a non-PII live notification broadcast over GET /inbox/events.
// ApartmentID is used server-side to filter events for property-scoped
// delegated members and is omitted from the JSON wire payload.
type Event struct {
	Type        string `json:"type"`
	ThreadID    int64  `json:"thread_id,omitempty"`
	Unread      int    `json:"unread"`
	ApartmentID int64  `json:"-"`
}

// Broker fans out tenant-scoped inbox updates to connected SSE clients.
// Slow clients never block publishers (buffered channel with drop-oldest).
type Broker struct {
	mu   sync.RWMutex
	subs map[int64]map[chan Event]struct{}
}

// NewBroker creates an empty SSE broker.
func NewBroker() *Broker {
	return &Broker{subs: make(map[int64]map[chan Event]struct{})}
}

// Subscribe registers a listener for ownerID and returns its channel plus an
// idempotent unsubscribe callback.
func (b *Broker) Subscribe(ownerID int64) (<-chan Event, func()) {
	ch := make(chan Event, 16)
	b.mu.Lock()
	set := b.subs[ownerID]
	if set == nil {
		set = make(map[chan Event]struct{})
		b.subs[ownerID] = set
	}
	set[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			if s := b.subs[ownerID]; s != nil {
				delete(s, ch)
				if len(s) == 0 {
					delete(b.subs, ownerID)
				}
			}
			b.mu.Unlock()
		})
	}
}

// Publish broadcasts ev to all active subscribers of ownerID without blocking.
func (b *Broker) Publish(ownerID int64, ev Event) {
	if b == nil {
		return
	}
	b.mu.RLock()
	set := b.subs[ownerID]
	if len(set) == 0 {
		b.mu.RUnlock()
		return
	}
	targets := make([]chan Event, 0, len(set))
	for ch := range set {
		targets = append(targets, ch)
	}
	b.mu.RUnlock()

	for _, ch := range targets {
		select {
		case ch <- ev:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// InboxEventsHandler serves GET /inbox/events using Havel's Flush-safe SSE
// pattern. Enforces login and HasInbox capability (404 when not Ultra).
func InboxEventsHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		owner := h.Workspace.ID

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		flusher, _ := w.(http.Flusher)

		sendSSE := func(ev Event) error {
			raw, err := json.Marshal(ev)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return err
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		}

		countUnread := func() int {
			if len(h.AllowedApartmentIDs) > 0 {
				if counter, ok := deps.store().(ScopedUnreadCounter); ok {
					if n, err := counter.CountUnreadScoped(r.Context(), owner, h.AllowedApartmentIDs); err == nil {
						return n
					}
				}
				return 0
			}
			if counter, ok := deps.store().(UnreadCounter); ok {
				if n, err := counter.CountUnread(r.Context(), owner); err == nil {
					return n
				}
			}
			return 0
		}

		if err := sendSSE(Event{Type: "connected", Unread: countUnread()}); err != nil {
			return
		}

		if deps.Broker == nil {
			return
		}
		ch, unsub := deps.Broker.Subscribe(owner)
		defer unsub()

		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()

		revalidateDelegated := func(ctx context.Context) bool {
			if !h.Delegated || deps.Pool == nil {
				return true
			}
			var role, scopeJSON, status string
			err := deps.Pool.QueryRow(ctx, `SELECT role, property_scope_json, status
				FROM workspace_member
				WHERE owner_user_id = $1 AND member_user_id = $2
				ORDER BY id DESC LIMIT 1`,
				owner, h.Account.ID,
			).Scan(&role, &scopeJSON, &status)
			if err != nil || status != "active" || !team.Can(role, team.PermInboxWrite) {
				return false
			}
			var allowed []int64
			if err := json.Unmarshal([]byte(scopeJSON), &allowed); err != nil {
				return false
			}
			h.WorkspaceRole = role
			h.AllowedApartmentIDs = allowed
			return true
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				if !revalidateDelegated(r.Context()) {
					return
				}
				if len(h.AllowedApartmentIDs) > 0 {
					if ev.ApartmentID == 0 || !h.CanAccessApartment(ev.ApartmentID) {
						continue
					}
					ev.Unread = countUnread()
				}
				if err := sendSSE(ev); err != nil {
					return
				}
			case <-ping.C:
				if !revalidateDelegated(r.Context()) {
					return
				}
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}
}
