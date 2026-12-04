package webhooks

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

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
