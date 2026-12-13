package pmsweb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

var (
	adminActionsNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	adminActionsSeq atomic.Int64
)

func adminActionsClock() time.Time { return adminActionsNow }

func adminActionsPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_admin_pms_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../../migrations_pg/*.sql")
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func adminActionsUser(t *testing.T, pool *pgxpool.Pool, username string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// adminActionsMessage returns the message ID and its thread ID. The body holds a
// marker string so the PII test can prove the admin page never loads it.
func adminActionsMessage(t *testing.T, pool *pgxpool.Pool, owner int64, state, created string) (msgID, threadID int64) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_thread (owner_user_id, provider, external_thread_id, last_message_at, created_at, updated_at)
		VALUES ($1, 'channex', $2, $3, $3, $3) RETURNING id`,
		owner, fmt.Sprintf("thr-%d", adminActionsSeq.Add(1)), created).Scan(&threadID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO inbox_message (thread_id, owner_user_id, sender, body, state, created_at)
		VALUES ($1, $2, 'guest', 'GUEST-SECRET-BODY', $3, $4) RETURNING id`,
		threadID, owner, state, created).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	return msgID, threadID
}

func adminActionsUnmapped(t *testing.T, pool *pgxpool.Pool, extProp, receivedAt string, resolvedAt *string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO pms_unmapped_revision
		(revision_id, provider, external_property_id, external_booking_id, status, received_at, resolved_at)
		VALUES ($1, 'channex', $2, '', 'new', $3, $4)`,
		fmt.Sprintf("rev-%d", adminActionsSeq.Add(1)), extProp, receivedAt, resolvedAt); err != nil {
		t.Fatal(err)
	}
}

func adminActionsState(t *testing.T, pool *pgxpool.Pool, msgID int64) (string, *string) {
	t.Helper()
	var state string
	var sentAt *string
	if err := pool.QueryRow(context.Background(), `SELECT state, sent_at FROM inbox_message WHERE id = $1`, msgID).Scan(&state, &sentAt); err != nil {
		t.Fatal(err)
	}
	return state, sentAt
}

func adminActionsAuditCount(t *testing.T, pool *pgxpool.Pool, action string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action = $1`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// adminActionsLogin seeds a real user so audit.actor_user_id satisfies its foreign key.
func adminActionsLogin(t *testing.T, pool *pgxpool.Pool, role string) LoginFunc {
	t.Helper()
	id := adminActionsUser(t, pool, fmt.Sprintf("%s-login-%d", role, adminActionsSeq.Add(1)))
	acct := session.Account{ID: id, Username: role, Role: role}
	return func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) {
		return &session.Host{Account: acct}, nil
	}
}

func adminCSRF(ok bool) func(http.ResponseWriter, *http.Request, time.Time) bool {
	return func(http.ResponseWriter, *http.Request, time.Time) bool { return ok }
}

func adminPost(handler http.HandlerFunc, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestAdminActionsRejectNonAdminAndMissingCSRFPG(t *testing.T) {
	pool := adminActionsPool(t)
	owner := adminActionsUser(t, pool, "admin-guard-host")
	msg, _ := adminActionsMessage(t, pool, owner, "unknown_outcome", "2026-12-08T08:00:00Z")
	replayCalls := 0
	replay := func(context.Context, string) (int, int, error) { replayCalls++; return 0, 0, nil }
	resolveForm := url.Values{"message_id": {fmt.Sprint(msg)}, "resolution": {"sent"}}
	replayForm := url.Values{"external_property_id": {"prop-9"}}

	host := AdminActionDeps{Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "host"), CSRF: adminCSRF(true), Replay: replay}
	if rec := adminPost(AdminReplayUnmappedHandler(host), "/admin/pms/replay-unmapped", replayForm); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin replay status %d, want 403", rec.Code)
	}
	if rec := adminPost(AdminResolveSendHandler(host), "/admin/pms/resolve-send", resolveForm); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin resolve status %d, want 403", rec.Code)
	}

	noCSRF := AdminActionDeps{Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"), CSRF: adminCSRF(false), Replay: replay}
	if rec := adminPost(AdminReplayUnmappedHandler(noCSRF), "/admin/pms/replay-unmapped", replayForm); rec.Code != http.StatusForbidden {
		t.Fatalf("missing-CSRF replay status %d, want 403", rec.Code)
	}
	if rec := adminPost(AdminResolveSendHandler(noCSRF), "/admin/pms/resolve-send", resolveForm); rec.Code != http.StatusForbidden {
		t.Fatalf("missing-CSRF resolve status %d, want 403", rec.Code)
	}

	if replayCalls != 0 {
		t.Fatalf("rejected requests reached replay %d times", replayCalls)
	}
	if state, _ := adminActionsState(t, pool, msg); state != "unknown_outcome" {
		t.Fatalf("rejected resolve changed state to %q", state)
	}
	if n := adminActionsAuditCount(t, pool, "pms_unknown_send_resolved"); n != 0 {
		t.Fatalf("rejected resolve wrote %d audit rows", n)
	}
}

func TestAdminReplayUnmappedPG(t *testing.T) {
	pool := adminActionsPool(t)
	var calls []string
	deps := AdminActionDeps{
		Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"), CSRF: adminCSRF(true),
		Replay: func(_ context.Context, id string) (int, int, error) {
			calls = append(calls, id)
			return 2, 0, nil
		},
	}
	// With UBYHOST_PMS_ENABLED off and no explicit override, replay is blocked (409).
	recOff := adminPost(AdminReplayUnmappedHandler(deps), "/admin/pms/replay-unmapped",
		url.Values{"external_property_id": {"prop-9"}})
	if recOff.Code != http.StatusConflict || len(calls) != 0 {
		t.Fatalf("PMS-off replay without override: status=%d calls=%v, want 409 and 0 calls", recOff.Code, calls)
	}
	deps.Getenv = func(k string) string {
		if k == "UBYHOST_PMS_ENABLED" || k == "UBYHOST_ULTRA_ENABLED" {
			return "1"
		}
		return ""
	}
	rec := adminPost(AdminReplayUnmappedHandler(deps), "/admin/pms/replay-unmapped",
		url.Values{"external_property_id": {"prop-9"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin/pms?notice=replayed" {
		t.Fatalf("location %q", loc)
	}
	if len(calls) != 1 || calls[0] != "prop-9" {
		t.Fatalf("replay calls %v, want [prop-9]", calls)
	}
	if n := adminActionsAuditCount(t, pool, "pms_unmapped_replayed"); n != 1 {
		t.Fatalf("audit rows %d, want 1", n)
	}

	bad := adminPost(AdminReplayUnmappedHandler(deps), "/admin/pms/replay-unmapped", url.Values{"external_property_id": {""}})
	if bad.Code != http.StatusBadRequest || len(calls) != 1 {
		t.Fatalf("empty property id status %d, calls %v", bad.Code, calls)
	}
}

func TestAdminResolveSendPG(t *testing.T) {
	pool := adminActionsPool(t)
	ctx := context.Background()
	owner := adminActionsUser(t, pool, "admin-resolve-host")
	sentMsg, _ := adminActionsMessage(t, pool, owner, "unknown_outcome", "2026-12-08T08:00:00Z")
	failMsg, _ := adminActionsMessage(t, pool, owner, "unknown_outcome", "2026-12-08T09:00:00Z")
	alreadySent, _ := adminActionsMessage(t, pool, owner, "sent", "2026-12-08T10:00:00Z")
	deps := AdminActionDeps{Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"), CSRF: adminCSRF(true)}
	resolve := AdminResolveSendHandler(deps)

	rec := adminPost(resolve, "/admin/pms/resolve-send", url.Values{"message_id": {fmt.Sprint(sentMsg)}, "resolution": {"sent"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/pms?notice=resolved" {
		t.Fatalf("resolve sent: status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if state, sentAt := adminActionsState(t, pool, sentMsg); state != "sent" || sentAt == nil || *sentAt != "2026-12-09T12:00:00Z" {
		t.Fatalf("sent resolution: state %q sent_at %v", state, sentAt)
	}

	rec = adminPost(resolve, "/admin/pms/resolve-send", url.Values{"message_id": {fmt.Sprint(failMsg)}, "resolution": {"failed"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("resolve failed: status %d", rec.Code)
	}
	if state, sentAt := adminActionsState(t, pool, failMsg); state != "failed" || sentAt != nil {
		t.Fatalf("failed resolution: state %q sent_at %v", state, sentAt)
	}

	rec = adminPost(resolve, "/admin/pms/resolve-send", url.Values{"message_id": {fmt.Sprint(alreadySent)}, "resolution": {"failed"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("resolve non-unknown status %d, want 409", rec.Code)
	}
	if state, _ := adminActionsState(t, pool, alreadySent); state != "sent" {
		t.Fatalf("non-unknown message changed to %q", state)
	}

	rec = adminPost(resolve, "/admin/pms/resolve-send", url.Values{"message_id": {fmt.Sprint(sentMsg)}, "resolution": {"draft"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid resolution status %d, want 400", rec.Code)
	}

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action = 'pms_unknown_send_resolved' AND owner_user_id = $1`, owner).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("resolve audit rows %d, want 2", n)
	}
}

func TestAdminHealthLoadsOpsWithoutPIIPG(t *testing.T) {
	pool := adminActionsPool(t)
	owner := adminActionsUser(t, pool, "admin-health-host")
	msg, thread := adminActionsMessage(t, pool, owner, "unknown_outcome", "2026-12-09T08:00:00Z")
	adminActionsUnmapped(t, pool, "prop-9", "2026-12-09T10:00:00Z", nil)
	adminActionsUnmapped(t, pool, "prop-9", "2026-12-09T09:00:00Z", nil)
	resolved := "2026-12-09T11:00:00Z"
	adminActionsUnmapped(t, pool, "prop-9", "2026-12-09T07:00:00Z", &resolved)

	var got AdminHealthData
	rec := httptest.NewRecorder()
	AdminHealthHandler(AdminHealthDeps{
		Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"), Source: fakeAdminSource{},
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data AdminHealthData) error {
			got = data
			_, err := w.Write([]byte("ok"))
			return err
		},
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/pms?notice=replayed", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if got.Notice == "" || got.Notice == adminNoticeKeys["replayed"] {
		t.Fatalf("notice %q not mapped through i18n", got.Notice)
	}
	wantGroup := AdminUnmappedRow{ExternalPropertyID: "prop-9", Count: 2, OldestAge: "3 h"}
	if len(got.UnmappedGroups) != 1 || got.UnmappedGroups[0] != wantGroup {
		t.Fatalf("unmapped groups %+v, want [%+v]", got.UnmappedGroups, wantGroup)
	}
	wantSend := AdminUnknownSendRow{MessageID: msg, ThreadID: thread, OwnerUserID: owner, Age: "4 h"}
	if len(got.UnknownSends) != 1 || got.UnknownSends[0] != wantSend {
		t.Fatalf("unknown sends %+v, want [%+v]", got.UnknownSends, wantSend)
	}
	blob, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "GUEST-SECRET-BODY") {
		t.Fatal("admin data carries a message body")
	}
}

func TestAdminSurfacesAndResolvesStaleSendingAfterCrashPG(t *testing.T) {
	pool := adminActionsPool(t)
	ctx := context.Background()
	owner := adminActionsUser(t, pool, "stale-send-host")
	staleID, _ := adminActionsMessage(t, pool, owner, "sending", "2026-12-09T11:50:00Z")
	freshID, _ := adminActionsMessage(t, pool, owner, "sending", "2026-12-09T11:59:30Z")

	var got AdminHealthData
	rec := httptest.NewRecorder()
	AdminHealthHandler(AdminHealthDeps{
		Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"), Source: fakeAdminSource{},
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data AdminHealthData) error {
			got = data
			_, err := w.Write([]byte("ok"))
			return err
		},
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/pms", nil))
	if rec.Code != http.StatusOK || len(got.UnknownSends) != 1 || got.UnknownSends[0].MessageID != staleID {
		t.Fatalf("expected only stale sending msg %d surfaced, got %+v", staleID, got.UnknownSends)
	}

	// Fresh in-flight sending row must return 409 (not prematurely resolved).
	actDeps := AdminActionDeps{
		Pool: pool, Now: adminActionsClock, Login: adminActionsLogin(t, pool, "admin"),
		CSRF: func(http.ResponseWriter, *http.Request, time.Time) bool { return true },
	}
	freshReq := httptest.NewRequest(http.MethodPost, "/admin/pms/resolve-send",
		strings.NewReader(url.Values{"message_id": {fmt.Sprint(freshID)}, "resolution": {"failed"}}.Encode()))
	freshReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	freshRec := httptest.NewRecorder()
	AdminResolveSendHandler(actDeps).ServeHTTP(freshRec, freshReq)
	if freshRec.Code != http.StatusConflict {
		t.Fatalf("fresh sending resolve = %d, want 409", freshRec.Code)
	}

	// Stale post-crash sending row resolves cleanly to failed (zero automatic resend).
	staleReq := httptest.NewRequest(http.MethodPost, "/admin/pms/resolve-send",
		strings.NewReader(url.Values{"message_id": {fmt.Sprint(staleID)}, "resolution": {"failed"}}.Encode()))
	staleReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	staleRec := httptest.NewRecorder()
	AdminResolveSendHandler(actDeps).ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusSeeOther {
		t.Fatalf("stale sending resolve = %d, want 303", staleRec.Code)
	}
	var st string
	if err := pool.QueryRow(ctx, `SELECT state FROM inbox_message WHERE id = $1`, staleID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != "failed" {
		t.Fatalf("resolved stale sending state = %q, want failed", st)
	}
}
