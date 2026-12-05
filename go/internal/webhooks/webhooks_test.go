package webhooks

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
