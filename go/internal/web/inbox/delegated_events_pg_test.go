package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type flushRecorder struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
}

func newFlushRecorder() *flushRecorder {
	return &flushRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}, 16),
	}
}

func (r *flushRecorder) Flush() {
	r.ResponseRecorder.Flush()
	select {
	case r.flushed <- struct{}{}:
	default:
	}
}

func waitForSubscriber(t *testing.T, b *Broker, ownerID int64, done <-chan struct{}) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		b.mu.RLock()
		n := len(b.subs[ownerID])
		b.mu.RUnlock()
		if n > 0 {
			return
		}
		select {
		case <-done:
			return
		case <-deadline.C:
			t.Fatalf("timed out waiting for SSE subscriber for owner %d", ownerID)
		case <-ticker.C:
		}
	}
}

func waitForFlushes(t *testing.T, ch <-chan struct{}, want int, done <-chan struct{}) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for got := 0; got < want; got++ {
		select {
		case <-ch:
		case <-done:
			return
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d SSE flushes (got %d)", want, got)
		}
	}
}

func parseSSEEvents(t *testing.T, body string) []Event {
	t.Helper()
	var out []Event
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("unmarshal SSE %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

// TestDelegatedInboxEventsAndUnreadCountsScopedPG exercises GET /inbox/events
// through a real delegated session (signed cookie + workspace_member row) with
// two properties in the same Ultra workspace. It verifies the scoped member
// receives only authorized unread totals and authorized thread activity events,
// while excluded-property events and unread totals stay outside the stream.
func TestDelegatedInboxEventsAndUnreadCountsScopedPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	secret := "delegated-inbox-secret-0123456789abcdef"

	var ownerID, memberID, aptAllowed, aptExcluded int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('del-inb-owner@ex.test', 'del-inb-owner@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('del-inb-member@ex.test', 'del-inb-member@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&memberID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, plan, status, updated_at)
		VALUES ($1, 'ultra', 'active', $2)`, ownerID, nowStr); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{ownerID, memberID} {
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, $4, 'backfill')`, uid, doc[0], doc[1], nowStr); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Allowed Flat', 1, 'inb-allow', $2) RETURNING id`, ownerID, nowStr).Scan(&aptAllowed); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Excluded Flat', 1, 'inb-excl', $2) RETURNING id`, ownerID, nowStr).Scan(&aptExcluded); err != nil {
		t.Fatal(err)
	}
	scopeJSON := fmt.Sprintf("[%d]", aptAllowed)
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_member (owner_user_id, member_user_id, email, role, property_scope_json, status, invited_at, updated_at)
		VALUES ($1, $2, 'del-inb-member@ex.test', 'manager', $3, 'active', $4, $4)`,
		ownerID, memberID, scopeJSON, nowStr); err != nil {
		t.Fatal(err)
	}

	// Seed 1 unread thread on aptAllowed and 2 unread threads on aptExcluded
	// (workspace total = 3, scoped member total = 1).
	var threadAllowed, threadExcluded1, threadExcluded2 int64
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-allow-1', 'ABB', 'Allowed Guest', false, false, true, $3, $3, $3) RETURNING id`,
		ownerID, aptAllowed, nowStr).Scan(&threadAllowed); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-excl-1', 'BDC', 'Excluded Guest 1', false, false, true, $3, $3, $3) RETURNING id`,
		ownerID, aptExcluded, nowStr).Scan(&threadExcluded1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'ext-excl-2', 'BDC', 'Excluded Guest 2', false, false, true, $3, $3, $3) RETURNING id`,
		ownerID, aptExcluded, nowStr).Scan(&threadExcluded2); err != nil {
		t.Fatal(err)
	}

	broker := NewBroker()
	deps := InboxDeps{
		Pool:   pool,
		Broker: broker,
		Getenv: func(k string) string {
			switch k {
			case "UBYHOST_SECRET_KEY":
				return secret
			case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
				return "1"
			case "UBYHOST_TERMS_VERSION":
				return "t1"
			case "UBYHOST_PRIVACY_VERSION":
				return "p1"
			case "UBYHOST_DPA_VERSION":
				return "d1"
			}
			return ""
		},
		Now: func() time.Time { return now },
	}
	handler := InboxEventsHandler(deps)

	// 1. Delegated member stream scoped to [aptAllowed].
	memberTok := session.Sign(secret, map[string]any{"uid": memberID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
	mCtx, mCancel := context.WithCancel(context.Background())
	mReq := httptest.NewRequest(http.MethodGet, "/inbox/events", nil).WithContext(mCtx)
	mReq.AddCookie(&http.Cookie{Name: session.CookieName, Value: memberTok})
	mRec := newFlushRecorder()
	mDone := make(chan struct{})
	go func() {
		handler.ServeHTTP(mRec, mReq)
		close(mDone)
	}()

	waitForSubscriber(t, broker, ownerID, mDone)
	// Excluded-property event & unscoped/nil-apartment event must be dropped.
	broker.Publish(ownerID, Event{Type: "thread_updated", ThreadID: threadExcluded1, ApartmentID: aptExcluded, Unread: 3})
	broker.Publish(ownerID, Event{Type: "thread_updated", ThreadID: threadExcluded2, ApartmentID: 0, Unread: 3})
	// Authorized-property event must arrive with scoped unread count (1, not 3).
	broker.Publish(ownerID, Event{Type: "draft_ready", ThreadID: threadAllowed, ApartmentID: aptAllowed, Unread: 3})
	waitForFlushes(t, mRec.flushed, 2, mDone)
	mCancel()
	<-mDone

	if mRec.Code != http.StatusOK {
		t.Fatalf("delegated SSE status = %d, want 200", mRec.Code)
	}
	memberEvents := parseSSEEvents(t, mRec.Body.String())
	if len(memberEvents) != 2 {
		t.Fatalf("delegated member received %d events (%+v), want 2 (connected + authorized draft_ready)", len(memberEvents), memberEvents)
	}
	if memberEvents[0].Type != "connected" || memberEvents[0].Unread != 1 {
		t.Fatalf("delegated connected event = %+v, want {Type:connected Unread:1}", memberEvents[0])
	}
	if memberEvents[1].Type != "draft_ready" || memberEvents[1].ThreadID != threadAllowed || memberEvents[1].Unread != 1 {
		t.Fatalf("delegated live event = %+v, want {Type:draft_ready ThreadID:%d Unread:1}", memberEvents[1], threadAllowed)
	}

	// 2. Workspace owner stream sees workspace-wide unread count (3) and both properties.
	ownerTok, err := session.IssueSession(secret, ownerID, 1, session.IssueOptions{}, now)
	if err != nil {
		t.Fatal(err)
	}
	oCtx, oCancel := context.WithCancel(context.Background())
	oReq := httptest.NewRequest(http.MethodGet, "/inbox/events", nil).WithContext(oCtx)
	oReq.AddCookie(&http.Cookie{Name: session.CookieName, Value: ownerTok})
	oRec := newFlushRecorder()
	oDone := make(chan struct{})
	go func() {
		handler.ServeHTTP(oRec, oReq)
		close(oDone)
	}()

	waitForSubscriber(t, broker, ownerID, oDone)
	broker.Publish(ownerID, Event{Type: "thread_updated", ThreadID: threadExcluded1, ApartmentID: aptExcluded, Unread: 3})
	broker.Publish(ownerID, Event{Type: "draft_ready", ThreadID: threadAllowed, ApartmentID: aptAllowed, Unread: 3})
	waitForFlushes(t, oRec.flushed, 3, oDone)
	oCancel()
	<-oDone

	ownerEvents := parseSSEEvents(t, oRec.Body.String())
	if len(ownerEvents) != 3 {
		t.Fatalf("owner received %d events (%+v), want 3", len(ownerEvents), ownerEvents)
	}
	if ownerEvents[0].Type != "connected" || ownerEvents[0].Unread != 3 {
		t.Fatalf("owner connected event = %+v, want Unread:3", ownerEvents[0])
	}
	if ownerEvents[1].ThreadID != threadExcluded1 || ownerEvents[2].ThreadID != threadAllowed {
		t.Fatalf("owner live events = %+v, want threadExcluded1 then threadAllowed", ownerEvents[1:])
	}
}
