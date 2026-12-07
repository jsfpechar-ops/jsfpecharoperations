package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAllowBurstAndRefill(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	l := New(Config{RPS: 2, Burst: 3}, nil)
	l.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if !l.Allow("203.0.113.1") {
			t.Fatalf("request %d should be allowed within burst", i+1)
		}
	}
	if l.Allow("203.0.113.1") {
		t.Fatal("4th request should be rate limited")
	}
	// Another IP has its own bucket.
	if !l.Allow("203.0.113.2") {
		t.Fatal("different IP should be allowed")
	}
	// After 500ms at 2 RPS, 1 token is refilled.
	now = now.Add(500 * time.Millisecond)
	if !l.Allow("203.0.113.1") {
		t.Fatal("expected 1 refilled token after 500ms")
	}
	if l.Allow("203.0.113.1") {
		t.Fatal("expected bucket empty again")
	}
}

func TestBoundedMemoryEviction(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	l := New(Config{RPS: 10, Burst: 5, MaxKeys: 3, IdleTTL: time.Minute, SweepStep: time.Minute}, nil)
	l.now = func() time.Time { return now }

	for i, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4"} {
		now = now.Add(time.Second * time.Duration(i+1))
		if !l.Allow(ip) {
			t.Fatalf("expected %s allowed", ip)
		}
	}
	if len(l.buckets) > 3 {
		t.Fatalf("buckets = %d, want <= 3", len(l.buckets))
	}
}

func TestMiddlewareExemptAndResponses(t *testing.T) {
	env := map[string]string{
		"UBYHOST_TRUSTED_PROXY_CIDRS":     "10.0.0.0/8",
		"UBYHOST_GLOBAL_RATE_LIMIT_RPS":   "1",
		"UBYHOST_GLOBAL_RATE_LIMIT_BURST": "1",
	}
	getenv := func(k string) string { return env[k] }
	l := New(ConfigFromEnv(getenv), getenv)
	fixed := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return fixed }

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := l.Middleware(okHandler)

	// First request allowed.
	r1 := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	r1.RemoteAddr = "10.0.0.2:12345"
	r1.Header.Set("CF-Connecting-IP", "203.0.113.10")
	r1.Header.Set("Accept", "text/html")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first request = %d, want 200", rec1.Code)
	}

	// Second request from same CF-Connecting-IP gets branded HTML 429.
	r2 := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	r2.RemoteAddr = "10.0.0.2:12346"
	r2.Header.Set("CF-Connecting-IP", "203.0.113.10")
	r2.Header.Set("Accept", "text/html")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q, want 1", rec2.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec2.Body.String(), "Too many requests") {
		t.Fatalf("expected branded HTML body, got %q", rec2.Body.String())
	}

	// Non-HTML API request gets plain 429.
	r3 := httptest.NewRequest(http.MethodGet, "/api/foo", nil)
	r3.RemoteAddr = "10.0.0.2:12347"
	r3.Header.Set("CF-Connecting-IP", "203.0.113.10")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, r3)
	if rec3.Code != http.StatusTooManyRequests || strings.Contains(rec3.Body.String(), "<!doctype html>") {
		t.Fatalf("api 429 = %d body %q", rec3.Code, rec3.Body.String())
	}

	// Exempt paths bypass limiter.
	for _, p := range []string{"/healthz", "/metrics", "/watchdog/metrics", "/static/app.css"} {
		rx := httptest.NewRequest(http.MethodGet, p, nil)
		rx.RemoteAddr = "10.0.0.2:12348"
		rx.Header.Set("CF-Connecting-IP", "203.0.113.10")
		recx := httptest.NewRecorder()
		h.ServeHTTP(recx, rx)
		if recx.Code != http.StatusOK {
			t.Fatalf("exempt %s = %d, want 200", p, recx.Code)
		}
	}
}

func TestDisabledWhenRPSZero(t *testing.T) {
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}
	l := New(ConfigFromEnv(getenv), getenv)
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 100; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("iter %d = %d, want 200", i, rec.Code)
		}
	}
}
