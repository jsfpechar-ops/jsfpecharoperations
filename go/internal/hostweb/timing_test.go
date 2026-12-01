package hostweb

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestRequestTimingConcurrencyAndNilSafety(t *testing.T) {
	var nilRT *RequestTiming
	nilRT.AddShell(time.Millisecond)
	nilRT.AddRender(time.Millisecond)
	if got := nilRT.HeaderValue(10 * time.Millisecond); got != "app;dur=10.0" {
		t.Fatalf("nil HeaderValue = %q, want app;dur=10.0", got)
	}
	if s, r := nilRT.Breakdown(); s != 0 || r != 0 {
		t.Fatalf("nil Breakdown = %v, %v, want 0, 0", s, r)
	}

	ctx, rt := WithRequestTiming(context.Background())
	if got := TimingFromContext(ctx); got != rt {
		t.Fatal("TimingFromContext did not return attached RequestTiming")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rt.AddShell(time.Millisecond)
			rt.AddRender(500 * time.Microsecond)
			_ = rt.HeaderValue(20 * time.Millisecond)
			_, _ = rt.Breakdown()
		}()
	}
	wg.Wait()
	hv := rt.HeaderValue(25 * time.Millisecond)
	if !strings.Contains(hv, "app;dur=25.0") || !strings.Contains(hv, "shell;dur=8.0") || !strings.Contains(hv, "render;dur=4.0") {
		t.Fatalf("concurrent HeaderValue = %q", hv)
	}
}

func TestNoteSessionAndRefreshSession(t *testing.T) {
	const secret = "test-session-secret-0123456789abcdef"
	getenv := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return secret
		case "UBYHOST_PUBLIC_BASE_URL":
			return "https://app.ubyhost.test"
		default:
			return ""
		}
	}
	iat := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	later := iat.Add(25 * time.Hour)
	sooner := iat.Add(23 * time.Hour)

	// Nil receiver and context without RequestTiming are safe no-ops.
	var nilRT *RequestTiming
	if err := nilRT.RefreshSession(http.Header{}); err != nil {
		t.Fatalf("nil RefreshSession: %v", err)
	}
	NoteSession(context.Background(), map[string]any{"uid": int64(7), "rm": int64(1)}, getenv, later)

	t.Run("remember-me older than 24h refreshes", func(t *testing.T) {
		ctx, rt := WithRequestTiming(context.Background())
		payload := map[string]any{
			"uid": int64(7),
			"sv":  int64(2),
			"iat": iat.Unix(),
			"rf":  iat.Unix(),
			"rm":  int64(1),
		}
		NoteSession(ctx, payload, getenv, later)
		h := http.Header{}
		if err := rt.RefreshSession(h); err != nil {
			t.Fatalf("RefreshSession: %v", err)
		}
		cookies := h.Values("Set-Cookie")
		if len(cookies) != 1 {
			t.Fatalf("Set-Cookie count = %d, want 1: %v", len(cookies), cookies)
		}
		resp := &http.Response{Header: h}
		got := resp.Cookies()[0]
		if got.Name != session.CookieName || !got.Secure || !got.HttpOnly || got.MaxAge != session.SessionRememberMaxAge {
			t.Fatalf("unexpected refreshed cookie: %+v", got)
		}
		refreshedPayload, ok := session.ReadPayload(secret, got.Value, later)
		if !ok {
			t.Fatal("refreshed cookie failed ReadPayload")
		}
		if refreshedPayload["iat"] != iat.Unix() {
			t.Fatalf("iat = %v, want preserved %d", refreshedPayload["iat"], iat.Unix())
		}
		if refreshedPayload["rf"] != later.Unix() {
			t.Fatalf("rf = %v, want %d", refreshedPayload["rf"], later.Unix())
		}
	})

	t.Run("remember-me younger than 24h does not refresh", func(t *testing.T) {
		ctx, rt := WithRequestTiming(context.Background())
		payload := map[string]any{
			"uid": int64(7),
			"sv":  int64(2),
			"iat": iat.Unix(),
			"rf":  iat.Unix(),
			"rm":  int64(1),
		}
		NoteSession(ctx, payload, getenv, sooner)
		h := http.Header{}
		if err := rt.RefreshSession(h); err != nil {
			t.Fatalf("RefreshSession: %v", err)
		}
		if got := h.Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("unexpected Set-Cookie for young session: %v", got)
		}
	})

	t.Run("existing ubyhost_session Set-Cookie is not duplicated", func(t *testing.T) {
		ctx, rt := WithRequestTiming(context.Background())
		payload := map[string]any{
			"uid": int64(7),
			"sv":  int64(2),
			"iat": iat.Unix(),
			"rf":  iat.Unix(),
			"rm":  int64(1),
		}
		NoteSession(ctx, payload, getenv, later)
		h := http.Header{}
		h.Add("Set-Cookie", session.ClearSessionCookie(true).String())
		if err := rt.RefreshSession(h); err != nil {
			t.Fatalf("RefreshSession: %v", err)
		}
		if got := h.Values("Set-Cookie"); len(got) != 1 {
			t.Fatalf("Set-Cookie count = %d, want 1: %v", len(got), got)
		}
	})
}
