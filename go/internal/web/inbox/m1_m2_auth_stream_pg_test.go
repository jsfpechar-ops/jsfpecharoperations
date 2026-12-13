package inbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// TestM1ScopedInboxSettingsIsolationPG covers matrix A04 & A05:
//   - Property-scoped manager sees only their allowed property's journey controls
//     and cannot see or mutate workspace Leon settings or workspace guide cards.
//   - Submitting /inbox/settings/journey with omitted excluded-property fields and
//     a forged foreign-property field updates ONLY the allowed property.
//   - Unrestricted workspace-wide manager can still manage shared settings.
func TestM1ScopedInboxSettingsIsolationPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	secret := "m1-settings-scope-secret-0123456789abcdef"

	var ownerID, scopedMgrID, wideMgrID, aptA, aptB int64
	for _, u := range []struct {
		email string
		dst   *int64
	}{
		{"m1-owner@ex.test", &ownerID},
		{"m1-scoped@ex.test", &scopedMgrID},
		{"m1-wide@ex.test", &wideMgrID},
	} {
		if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
			VALUES ($1, $1, 'h', 'host', 1, 1, $2) RETURNING id`, u.email, nowStr).Scan(u.dst); err != nil {
			t.Fatal(err)
		}
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, $4, 'backfill')`, *u.dst, doc[0], doc[1], nowStr); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, _ = pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, plan, status, updated_at) VALUES ($1, 'ultra', 'active', $2)`, ownerID, nowStr)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at) VALUES ($1, 'Apt Alpha', 1, 'm1-a', $2) RETURNING id`, ownerID, nowStr).Scan(&aptA)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at) VALUES ($1, 'Apt Beta', 1, 'm1-b', $2) RETURNING id`, ownerID, nowStr).Scan(&aptB)
	for _, a := range []struct {
		id  int64
		ext string
	}{{aptA, "m1-ext-a"}, {aptB, "m1-ext-b"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, status, chat_enabled, auto_welcome_enabled, auto_reminder_enabled, created_at, updated_at)
			VALUES ($1, $2, 'channex', $3, 'rt', 'rp', 'active', true, true, true, $4, $4)`, ownerID, a.id, a.ext, nowStr); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = pool.Exec(ctx, `INSERT INTO workspace_member (owner_user_id, member_user_id, email, role, property_scope_json, status, invited_at, updated_at)
		VALUES ($1, $2, 'm1-scoped@ex.test', 'manager', $3, 'active', $4, $4),
		       ($1, $5, 'm1-wide@ex.test', 'manager', '[]', 'active', $4, $4)`,
		ownerID, scopedMgrID, fmt.Sprintf("[%d]", aptA), nowStr, wideMgrID)

	var cardID int64
	_ = pool.QueryRow(ctx, `INSERT INTO guide_item (apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out, video_url, visibility, state, source, sort_order, created_at, updated_at)
		VALUES (NULL, $1, 'wifi', 'custom', 'Shared WiFi Secret', '', 'Steps', '', '', 'booked', 'done', 'host', 900, $2, $2) RETURNING id`, ownerID, nowStr).Scan(&cardID)

	deps := InboxDeps{
		Pool: pool,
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
		Now:  func() time.Time { return now },
		CSRF: func(_ http.ResponseWriter, _ *http.Request, _ time.Time) bool { return true },
	}
	mux := http.NewServeMux()
	mux.Handle("GET /inbox/settings", InboxSettingsPageHandler(deps))
	mux.Handle("POST /inbox/settings/leon", InboxLeonSettingsPostHandler(deps))
	mux.Handle("POST /inbox/settings/journey", InboxJourneySettingsPostHandler(deps))
	mux.Handle("POST /inbox/settings/guide", InboxWorkspaceGuidePostHandler(deps))
	mux.Handle("POST /inbox/settings/guide/{id}/delete", InboxWorkspaceGuideDeleteHandler(deps))

	doReq := func(uid int64, method, path string, form url.Values) *httptest.ResponseRecorder {
		tok := session.Sign(secret, map[string]any{"uid": uid, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
		var body *strings.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		} else {
			body = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, body)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Scoped manager GET /inbox/settings sees Apt Alpha only; no Apt Beta, no shared Leon/Guide.
	rec := doReq(scopedMgrID, http.MethodGet, "/inbox/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped GET /inbox/settings = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(html, "Apt Alpha") {
		t.Fatalf("scoped settings missing authorized Apt Alpha")
	}
	for _, forbidden := range []string{"Apt Beta", "Shared WiFi Secret", "/inbox/settings/leon", "/inbox/settings/guide"} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("scoped settings leaked %q", forbidden)
		}
	}

	// 2. Scoped manager POST /inbox/settings/journey turns off Apt Alpha welcome; Apt Beta must stay true!
	form := url.Values{
		fmt.Sprintf("reminder_%d", aptA): {"1"},
		fmt.Sprintf("welcome_%d", aptB):  {"0"}, // forged/excluded field
	}
	recJ := doReq(scopedMgrID, http.MethodPost, "/inbox/settings/journey", form)
	if recJ.Code != http.StatusSeeOther {
		t.Fatalf("scoped POST /inbox/settings/journey = %d, want 303", recJ.Code)
	}
	var welA, remA, welB, remB bool
	_ = pool.QueryRow(ctx, `SELECT auto_welcome_enabled, auto_reminder_enabled FROM pms_property_map WHERE apartment_id = $1`, aptA).Scan(&welA, &remA)
	_ = pool.QueryRow(ctx, `SELECT auto_welcome_enabled, auto_reminder_enabled FROM pms_property_map WHERE apartment_id = $1`, aptB).Scan(&welB, &remB)
	if welA != false || remA != true {
		t.Fatalf("Apt Alpha journey = (%v,%v), want (false,true)", welA, remA)
	}
	if welB != true || remB != true {
		t.Fatalf("Apt Beta journey was clobbered: (%v,%v), want (true,true)", welB, remB)
	}

	// 3. Scoped manager cannot mutate shared Leon settings or workspace guide cards (403).
	if code := doReq(scopedMgrID, http.MethodPost, "/inbox/settings/leon", url.Values{"tone": {"formal"}, "czech_addressing": {"tykani"}, "auto_reply_level": {"2"}}).Code; code != http.StatusForbidden {
		t.Fatalf("scoped POST /inbox/settings/leon = %d, want 403", code)
	}
	if code := doReq(scopedMgrID, http.MethodPost, "/inbox/settings/guide", url.Values{"topic": {"wifi"}, "title": {"Hack"}, "steps": {"No"}}).Code; code != http.StatusForbidden {
		t.Fatalf("scoped POST /inbox/settings/guide = %d, want 403", code)
	}
	if code := doReq(scopedMgrID, http.MethodPost, fmt.Sprintf("/inbox/settings/guide/%d/delete", cardID), url.Values{}).Code; code != http.StatusForbidden {
		t.Fatalf("scoped POST /inbox/settings/guide/delete = %d, want 403", code)
	}

	// 4. Unrestricted workspace-wide manager CAN mutate shared Leon settings.
	if code := doReq(wideMgrID, http.MethodPost, "/inbox/settings/leon", url.Values{"tone": {"formal"}, "czech_addressing": {"tykani"}, "auto_reply_level": {"2"}}).Code; code != http.StatusSeeOther {
		t.Fatalf("wide manager POST /inbox/settings/leon = %d, want 303", code)
	}
}

// TestM2OpenSSEStreamRevalidatesScopeRoleAndRevocationPG covers matrix A06:
//   - While an SSE stream is already open for a delegated member:
//     1) Narrowing property_scope_json immediately suppresses events for the removed unit.
//     2) Revoking membership immediately closes the open SSE stream on the next event.
func TestM2OpenSSEStreamRevalidatesScopeRoleAndRevocationPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	secret := "m2-sse-reval-secret-0123456789abcdef"

	var ownerID, memberID, aptA, aptB int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('m2-owner@ex.test', 'm2-owner@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, email, password_hash, role, active, session_version, created_at)
		VALUES ('m2-mem@ex.test', 'm2-mem@ex.test', 'h', 'host', 1, 1, $1) RETURNING id`, nowStr).Scan(&memberID)
	for _, uid := range []int64{ownerID, memberID} {
		for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
			_, _ = pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
				VALUES ($1, $2, $3, $4, 'backfill')`, uid, doc[0], doc[1], nowStr)
		}
	}
	_, _ = pool.Exec(ctx, `INSERT INTO billing_account (owner_user_id, plan, status, updated_at) VALUES ($1, 'ultra', 'active', $2)`, ownerID, nowStr)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at) VALUES ($1, 'Apt A', 1, 'm2-a', $2) RETURNING id`, ownerID, nowStr).Scan(&aptA)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at) VALUES ($1, 'Apt B', 1, 'm2-b', $2) RETURNING id`, ownerID, nowStr).Scan(&aptB)

	var memberRowID int64
	_ = pool.QueryRow(ctx, `INSERT INTO workspace_member (owner_user_id, member_user_id, email, role, property_scope_json, status, invited_at, updated_at)
		VALUES ($1, $2, 'm2-mem@ex.test', 'manager', $3, 'active', $4, $4) RETURNING id`,
		ownerID, memberID, fmt.Sprintf("[%d,%d]", aptA, aptB), nowStr).Scan(&memberRowID)

	var thrA, thrB int64
	_ = pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'm2-ta', 'ABB', 'G A', false, false, true, $3, $3, $3) RETURNING id`, ownerID, aptA, nowStr).Scan(&thrA)
	_ = pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, apartment_id, provider, external_thread_id, channel_name, guest_display_name, is_inquiry, is_closed, needs_host, last_message_at, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'm2-tb', 'BDC', 'G B', false, false, true, $3, $3, $3) RETURNING id`, ownerID, aptB, nowStr).Scan(&thrB)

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

	tok := session.Sign(secret, map[string]any{"uid": memberID, "sv": int64(1), "iat": now.Unix(), "ws": ownerID}, now)
	sCtx, sCancel := context.WithCancel(context.Background())
	defer sCancel()
	req := httptest.NewRequest(http.MethodGet, "/inbox/events", nil).WithContext(sCtx)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(40 * time.Millisecond)
	// Narrow scope from [aptA, aptB] -> [aptA] while stream is open!
	if _, err := pool.Exec(ctx, `UPDATE workspace_member SET property_scope_json = $1 WHERE id = $2`, fmt.Sprintf("[%d]", aptA), memberRowID); err != nil {
		t.Fatal(err)
	}
	broker.Publish(ownerID, Event{Type: "thread_updated", ThreadID: thrB, ApartmentID: aptB, Unread: 2})
	broker.Publish(ownerID, Event{Type: "draft_ready", ThreadID: thrA, ApartmentID: aptA, Unread: 2})
	time.Sleep(40 * time.Millisecond)

	// Revoke membership while stream is still open -> next event must close stream immediately!
	if _, err := pool.Exec(ctx, `UPDATE workspace_member SET status = 'revoked' WHERE id = $1`, memberRowID); err != nil {
		t.Fatal(err)
	}
	broker.Publish(ownerID, Event{Type: "thread_updated", ThreadID: thrA, ApartmentID: aptA, Unread: 1})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		sCancel()
		t.Fatal("SSE stream did not close after membership revocation")
	}

	events := parseSSEEvents(t, rec.Body.String())
	if len(events) != 2 {
		t.Fatalf("events = %+v, want exactly 2 (connected + authorized thrA after narrowing)", events)
	}
	if events[0].Type != "connected" || events[0].Unread != 2 {
		t.Fatalf("connected = %+v, want Unread:2", events[0])
	}
	if events[1].ThreadID != thrA || events[1].Unread != 1 {
		t.Fatalf("live event after narrowing = %+v, want ThreadID:%d Unread:1", events[1], thrA)
	}
}
