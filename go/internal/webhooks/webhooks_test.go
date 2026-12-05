package webhooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type memStore struct {
	secret string
	recs   []WebhookRecord
	status map[string]int
	errs   map[string]string
}

func (m *memStore) List(context.Context, int64) ([]WebhookRecord, error) { return m.recs, nil }

func (m *memStore) Add(context.Context, int64, string, []string, time.Time) (string, WebhookRecord, error) {
	return "", WebhookRecord{}, errors.New("unused")
}

func (m *memStore) Delete(context.Context, int64, string, time.Time) error { return nil }

func (m *memStore) RecordDelivery(_ context.Context, _ int64, id string, status int, errMsg string, _ time.Time) error {
	m.status[id] = status
	m.errs[id] = errMsg
	return nil
}

func (m *memStore) DecryptSecret(WebhookRecord, time.Time) (string, error) { return m.secret, nil }

func TestMatchesEvent(t *testing.T) {
	if !(WebhookRecord{}).MatchesEvent("stay.created") {
		t.Error("empty filter must match every event")
	}
	if !(WebhookRecord{Events: []string{"*"}}).MatchesEvent("anything") {
		t.Error("wildcard must match every event")
	}
	only := WebhookRecord{Events: []string{"stay.updated"}}
	if !only.MatchesEvent("stay.updated") || only.MatchesEvent("stay.created") {
		t.Error("explicit filter must match only listed events")
	}
}

func TestNormalizeEvents(t *testing.T) {
	got, err := normalizeEvents([]string{" Stay.Created ", "stay.created", "", "*"})
	if err != nil || strings.Join(got, ",") != "stay.created,*" {
		t.Fatalf("normalize: got %v err=%v", got, err)
	}
	if _, err := normalizeEvents([]string{"stay created"}); !errors.Is(err, ErrInvalidEvent) {
		t.Errorf("invalid event accepted: %v", err)
	}
}

func TestSafeTransportBlocksPrivateAddresses(t *testing.T) {
	tr := newSafeTransport()
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "10.1.2.3:443", "169.254.169.254:80", "localhost:443"} {
		conn, err := tr.DialContext(context.Background(), "tcp", addr)
		if err == nil {
			conn.Close()
			t.Errorf("dial %s: expected block", addr)
		}
	}
}

func TestDeliverForOwnerFanOutAndRecordsStatus(t *testing.T) {
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := &memStore{
		secret: "whsec_test",
		status: map[string]int{},
		errs:   map[string]string{},
		recs: []WebhookRecord{
			{ID: "ok", URL: srv.URL + "/ok", Enabled: true},
			{ID: "fail", URL: srv.URL + "/fail", Enabled: true, Events: []string{"stay.created"}},
			{ID: "off", URL: srv.URL + "/off", Enabled: false},
			{ID: "other", URL: srv.URL + "/other", Enabled: true, Events: []string{"filing.rejected"}},
		},
	}
	ev := EventPayload{DeliveryID: "outbox_1", EventType: "stay.created", OwnerUserID: 7, OccurredAt: "2026-12-03T10:00:00Z", Data: map[string]any{"reservation_id": 42}}
	err := DeliverForOwner(context.Background(), store, srv.Client(), 7, ev, time.Unix(1_800_000_000, 0))
	if err == nil || !strings.Contains(err.Error(), "webhook fail") {
		t.Fatalf("expected joined error naming failing target, got %v", err)
	}
	if hits["/ok"] != 1 || hits["/fail"] != 1 || hits["/off"] != 0 || hits["/other"] != 0 {
		t.Errorf("unexpected fan-out: %v", hits)
	}
	if store.status["ok"] != http.StatusOK || store.status["fail"] != http.StatusInternalServerError || store.errs["fail"] == "" {
		t.Errorf("delivery not recorded: status=%v errs=%v", store.status, store.errs)
	}
}

func TestSettingsHandlersRequireLoginAndCSRF(t *testing.T) {
	dsn := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()
	deps := SettingsDeps{
		Pool: pool,
		Getenv: func(k string) string {
			if k == "UBYHOST_SECRET_KEY" {
				return "webhooks-handler-test-secret-key-0000"
			}
			return ""
		},
		Now:   func() time.Time { return time.Unix(1_800_000_000, 0) },
		Store: &memStore{status: map[string]int{}, errs: map[string]string{}},
	}
	rec := httptest.NewRecorder()
	SettingsPageHandler(deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/settings/webhooks", nil))
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous GET must redirect to login: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settings/webhooks", strings.NewReader("action=create&url=https%3A%2F%2Fhooks.example.com%2Fx"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	SettingsActionHandler(deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST must be rejected by CSRF: code=%d", rec.Code)
	}
}

func TestDeliverRejectsSensitiveKeysBeforeSending(t *testing.T) {
	_, err := Deliver(context.Background(), &http.Client{}, "https://hooks.example.com/x", "whsec", EventPayload{Data: map[string]any{"guest_email": "a@b.c"}}, time.Now())
	if err == nil {
		t.Fatal("payload with PII key must be rejected")
	}
}

func TestValidateTargetURLTrailingDot(t *testing.T) {
	if err := ValidateTargetURL("https://hooks.example.com./ubyhost"); err != nil {
		t.Errorf("trailing dot on public host should be accepted: %v", err)
	}
}

func TestValidateTargetURL(t *testing.T) {
	rejects := []string{
		"http://hooks.example.com/ubyhost",
		"https://localhost/hook",
		"https://127.0.0.1/hook",
		"https://10.0.0.1/hook",
		"https://169.254.169.254/latest",
		"https://[::1]/hook",
		"https://[fc00::1]/hook",
		"https://user:pw@hooks.example.com/x",
		"https://svc.internal/hook",
	}
	for _, u := range rejects {
		if err := ValidateTargetURL(u); err == nil {
			t.Errorf("expected rejection for %s", u)
		}
	}
	if err := ValidateTargetURL("https://hooks.example.com/ubyhost"); err != nil {
		t.Errorf("unexpected rejection: %v", err)
	}
	// Trailing dot on host must not bypass localhost/private checks (DNS trick).
	for _, u := range []string{
		"https://localhost./hook",
		"https://127.0.0.1./hook",
		"https://svc.internal./hook",
	} {
		if err := ValidateTargetURL(u); err == nil {
			t.Errorf("expected rejection for trailing-dot host %s", u)
		}
	}
}

func TestValidatePayload(t *testing.T) {
	bad := []map[string]any{
		{"passport_number": "X1"},
		{"outer": map[string]any{"guest_email": "a@b.c"}},
		{"password": "x"},
		{"list": []any{map[string]any{"phone_no": "1"}}},
	}
	for _, d := range bad {
		if err := ValidatePayload(d); err == nil {
			t.Errorf("expected rejection for %v", d)
		}
	}
	if err := ValidatePayload(map[string]any{"reservation_id": 42, "state": "sent"}); err != nil {
		t.Errorf("unexpected rejection: %v", err)
	}
}

func TestSignVerify(t *testing.T) {
	secret := "s3cret"
	body := []byte(`{"a":1}`)
	now := time.Unix(1_800_000_000, 0)
	hdr := SignPayload(secret, now.Unix(), body)

	if !VerifySignature(secret, hdr, body, now, 0) {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature(secret, hdr, []byte(`{"a":2}`), now, 0) {
		t.Error("tampered body accepted")
	}
	if VerifySignature("other", hdr, body, now, 0) {
		t.Error("wrong secret accepted")
	}
	if VerifySignature(secret, hdr, body, now.Add(6*time.Minute), 0) {
		t.Error("expired timestamp accepted")
	}
}

func TestNextRetryDelay(t *testing.T) {
	if got := NextRetryDelay(1); got != 30*time.Second {
		t.Errorf("attempt 1: got %v", got)
	}
	if got := NextRetryDelay(2); got != 60*time.Second {
		t.Errorf("attempt 2: got %v", got)
	}
	if got := NextRetryDelay(50); got != 4*time.Hour {
		t.Errorf("cap: got %v", got)
	}
}

func TestDeliver(t *testing.T) {
	const secret = "whsec"
	now := time.Unix(1_800_000_000, 0)
	var gotHdr http.Header
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHdr = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ev := EventPayload{DeliveryID: "d-1", EventType: "reservation.sent", OwnerUserID: 7, OccurredAt: "2026-12-03T10:00:00Z", Data: map[string]any{"reservation_id": 42}}
	code, err := Deliver(context.Background(), srv.Client(), srv.URL, secret, ev, now)
	if err != nil || code != http.StatusOK {
		t.Fatalf("deliver: code=%d err=%v", code, err)
	}
	checks := map[string]string{
		"Content-Type":       "application/json",
		"User-Agent":         "UbyHost-Webhooks/1.0",
		"X-Ubyhost-Event":    "reservation.sent",
		"X-Ubyhost-Delivery": "d-1",
	}
	for k, want := range checks {
		if got := gotHdr.Get(k); got != want {
			t.Errorf("header %s: got %q want %q", k, got, want)
		}
	}
	if sig := gotHdr.Get("X-Ubyhost-Signature-256"); !VerifySignature(secret, sig, gotBody, now, 0) {
		t.Error("received signature does not verify")
	}
}

func TestDeliverNilClientRejectsBlockedTarget(t *testing.T) {
	ev := EventPayload{Data: map[string]any{"reservation_id": 1}}
	_, err := Deliver(context.Background(), nil, "https://127.0.0.1/hook", "secret", ev, time.Now())
	if err == nil {
		t.Fatal("expected SSRF rejection when client is nil")
	}
}

func TestDeliverRejectsEmptySecret(t *testing.T) {
	_, err := Deliver(context.Background(), nil, "https://hooks.example.com/x", "", EventPayload{Data: map[string]any{}}, time.Now())
	if err == nil {
		t.Fatal("expected error for empty secret")
	}
}

func TestDeliverRejectsForbiddenPayload(t *testing.T) {
	ev := EventPayload{Data: map[string]any{"guest_email": "a@b.c"}}
	_, err := Deliver(context.Background(), http.DefaultClient, "https://hooks.example.com/x", "secret", ev, time.Now())
	if err == nil {
		t.Fatal("expected payload validation error")
	}
}

func TestDeliverRejectsPrivateTargetWhenClientNil(t *testing.T) {
	_, err := Deliver(context.Background(), nil, "https://127.0.0.1/hook", "secret", EventPayload{Data: map[string]any{"ok": true}}, time.Now())
	if err == nil {
		t.Fatal("expected SSRF guard to reject private target before HTTP")
	}
}

func TestDeliverNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	code, err := Deliver(context.Background(), srv.Client(), srv.URL, "k", EventPayload{Data: map[string]any{}}, time.Now())
	if err == nil || code != http.StatusInternalServerError {
		t.Errorf("expected error for 500, got code=%d err=%v", code, err)
	}
}

const (
	webhookTestSecret = "webhooks-store-test-secret-key-0000"
	webhookTestOwner  = int64(7)
)

func webhookTestGetenv() func(string) string {
	env := map[string]string{
		"UBYHOST_SECRET_KEY":      webhookTestSecret,
		"UBYHOST_DATA_KEYS":       base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		"UBYHOST_TERMS_VERSION":   "t1",
		"UBYHOST_PRIVACY_VERSION": "p1",
		"UBYHOST_DPA_VERSION":     "d1",
	}
	return func(k string) string { return env[k] }
}

// webhookTestPool makes a throwaway database from UBYHOST_TEST_DATABASE_URL and applies App/migrations_pg to it.
func webhookTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_webhooks_%d", time.Now().UnixNano())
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
			t.Errorf("admin connect for cleanup failed")
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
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
	webhookTestMigrate(t, pool)
	return pool
}

func webhookTestMigrate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	files, err := filepath.Glob("../../../App/migrations_pg/*.sql")
	if err != nil || len(files) == 0 {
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
		if _, err := pool.Exec(context.Background(), up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
}

// seedWebhookOwner inserts an active host account and removes its settings and audit rows at cleanup.
func seedWebhookOwner(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, created_at, role, active, session_version)
		VALUES ($1, 'webhooks-owner', 'x', '2026-01-01T00:00:00+00:00', 'host', 1, 1)`, webhookTestOwner); err != nil {
		t.Fatal(err)
	}
	for _, doc := range [][2]string{{"terms", "t1"}, {"privacy", "p1"}, {"dpa", "d1"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
			VALUES ($1, $2, $3, '2026-01-01T00:00:00+00:00', 'clickwrap')`, webhookTestOwner, doc[0], doc[1]); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		if _, err := pool.Exec(ctx, `DELETE FROM legal_acceptance WHERE user_account_id = $1`, webhookTestOwner); err != nil {
			t.Errorf("cleanup legal_acceptance: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM audit WHERE owner_user_id = $1`, webhookTestOwner); err != nil {
			t.Errorf("cleanup audit: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, settingsKey(webhookTestOwner)); err != nil {
			t.Errorf("cleanup settings: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM user_account WHERE id = $1`, webhookTestOwner); err != nil {
			t.Errorf("cleanup user: %v", err)
		}
	})
}

func countWebhookAudit(t *testing.T, pool *pgxpool.Pool, action, detail string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM audit WHERE owner_user_id = $1 AND action = $2 AND detail = $3`,
		webhookTestOwner, action, detail).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPGStoreRoundTrip(t *testing.T) {
	pool := webhookTestPool(t)
	seedWebhookOwner(t, pool)
	ctx := context.Background()
	store := PGStore{Pool: pool, Getenv: webhookTestGetenv()}
	now := time.Unix(1_800_000_000, 0)

	raw, rec, err := store.Add(ctx, webhookTestOwner, "https://hooks.example.com/ubyhost", []string{"stay.created"}, now)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !strings.HasPrefix(raw, "whsec_") {
		t.Fatalf("raw secret %q lacks whsec_ prefix", raw)
	}
	if rec.SecretEnc == "" || rec.SecretEnc == raw {
		t.Fatalf("secret must be stored encrypted, SecretEnc=%q", rec.SecretEnc)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, settingsKey(webhookTestOwner)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, raw) || !strings.Contains(stored, rec.SecretEnc) {
		t.Fatalf("settings row must hold only the encrypted secret")
	}
	if n := countWebhookAudit(t, pool, "webhook_created", "id="+rec.ID); n != 1 {
		t.Fatalf("webhook_created audit rows = %d, want 1", n)
	}
	if got, err := store.DecryptSecret(rec, now); err != nil || got != raw {
		t.Fatalf("decrypt: got %q err=%v, want the raw secret", got, err)
	}

	list, err := store.List(ctx, webhookTestOwner)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ID != rec.ID {
		t.Fatalf("list = %+v, want the created webhook", list)
	}
	body, _ := json.Marshal(list)
	if strings.Contains(string(body), raw) {
		t.Fatal("List exposed the plaintext secret")
	}

	later := now.Add(time.Minute)
	if err := store.RecordDelivery(ctx, webhookTestOwner, rec.ID, http.StatusBadGateway, "upstream timeout", later); err != nil {
		t.Fatalf("record delivery: %v", err)
	}
	list, err = store.List(ctx, webhookTestOwner)
	if err != nil || len(list) != 1 {
		t.Fatalf("list after delivery: %+v err=%v", list, err)
	}
	if list[0].LastStatus != http.StatusBadGateway || list[0].LastError != "upstream timeout" || list[0].LastDeliveredAt != utcStamp(later) {
		t.Fatalf("delivery not persisted: status=%d err=%q at=%q", list[0].LastStatus, list[0].LastError, list[0].LastDeliveredAt)
	}

	if err := store.Delete(ctx, webhookTestOwner, rec.ID, later); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if list, err := store.List(ctx, webhookTestOwner); err != nil || len(list) != 0 {
		t.Fatalf("list after delete: %+v err=%v", list, err)
	}
	if n := countWebhookAudit(t, pool, "webhook_deleted", "id="+rec.ID); n != 1 {
		t.Fatalf("webhook_deleted audit rows = %d, want 1", n)
	}
}

func webhookSessionCookie(now time.Time) *http.Cookie {
	return &http.Cookie{Name: session.CookieName, Value: session.Sign(webhookTestSecret, map[string]any{"uid": webhookTestOwner, "sv": 1}, now)}
}

func TestSettingsCreateShowsSecretOnce(t *testing.T) {
	pool := webhookTestPool(t)
	seedWebhookOwner(t, pool)
	now := time.Unix(1_800_000_000, 0)
	deps := SettingsDeps{Pool: pool, Getenv: webhookTestGetenv(), Now: func() time.Time { return now }}

	const nonce = "webhooks-csrf-nonce-0000000000"
	sum := sha256.Sum256([]byte(nonce))
	csrf, err := secure.NewTimedSerializer(webhookTestSecret, "ubyhost-csrf").
		Dumps(map[string]any{"nonce": hex.EncodeToString(sum[:])}, now)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"action": {"create"},
		"url":    {"https://hooks.example.com/ubyhost"},
		"events": {"stay.created"},
		"_csrf":  {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/settings/webhooks", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "ubyhost_csrf", Value: nonce})
	req.AddCookie(webhookSessionCookie(now))
	rec := httptest.NewRecorder()
	SettingsActionHandler(deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: status %d body=%q", rec.Code, rec.Body.String())
	}
	m := regexp.MustCompile(`id="webhook-new-secret">([^<]+)<`).FindStringSubmatch(rec.Body.String())
	if m == nil || !strings.HasPrefix(m[1], "whsec_") {
		t.Fatal("create response does not show the new whsec_ secret once")
	}
	secret := m[1]

	get := httptest.NewRequest(http.MethodGet, "/settings/webhooks", nil)
	get.AddCookie(webhookSessionCookie(now))
	getRec := httptest.NewRecorder()
	SettingsPageHandler(deps).ServeHTTP(getRec, get)
	if getRec.Code != http.StatusOK {
		t.Fatalf("list: status %d", getRec.Code)
	}
	page := getRec.Body.String()
	if strings.Contains(page, secret) {
		t.Fatal("GET /settings/webhooks exposed the full secret after creation")
	}
	if prefix := secret[:secretDisplayLen] + "..."; !strings.Contains(page, prefix) {
		t.Fatalf("GET /settings/webhooks does not show the prefix %q", prefix)
	}
	if strings.Contains(page, `id="webhook-new-secret"`) {
		t.Fatal("GET /settings/webhooks still renders the one-time secret card")
	}
}
