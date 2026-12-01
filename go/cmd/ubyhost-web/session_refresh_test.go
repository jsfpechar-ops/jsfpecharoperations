package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestWrapWithSlidingSessionRefresh(t *testing.T) {
	const secret = "test-wrap-session-secret-0123456789abcdef"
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
	aged := iat.Add(25 * time.Hour)
	fresh := iat.Add(12 * time.Hour)
	payload := map[string]any{
		"uid": int64(42),
		"sv":  int64(3),
		"iat": iat.Unix(),
		"rf":  iat.Unix(),
		"rm":  int64(1),
	}

	m := &metrics{counts: map[key]int64{}}

	t.Run("remember-me older than 24h refreshes on GET and POST", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			h := m.wrapWith("/stays", func(w http.ResponseWriter, r *http.Request) {
				hostweb.NoteSession(r.Context(), payload, getenv, aged)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			}, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, "/stays", nil))

			cookies := rec.Result().Cookies()
			var sessionCookies []*http.Cookie
			for _, c := range cookies {
				if c.Name == session.CookieName {
					sessionCookies = append(sessionCookies, c)
				}
			}
			if len(sessionCookies) != 1 {
				t.Fatalf("%s: got %d ubyhost_session cookies, want 1", method, len(sessionCookies))
			}
			c := sessionCookies[0]
			if !c.Secure || !c.HttpOnly || c.MaxAge != session.SessionRememberMaxAge {
				t.Fatalf("%s: unexpected cookie attributes: %+v", method, c)
			}
			gotPayload, ok := session.ReadPayload(secret, c.Value, aged)
			if !ok {
				t.Fatalf("%s: refreshed cookie failed verification", method)
			}
			if gotPayload["iat"] != iat.Unix() || gotPayload["rf"] != aged.Unix() {
				t.Fatalf("%s: payload iat=%v rf=%v, want iat=%d rf=%d",
					method, gotPayload["iat"], gotPayload["rf"], iat.Unix(), aged.Unix())
			}
		}
	})

	t.Run("remember-me younger than 24h does not re-issue", func(t *testing.T) {
		h := m.wrapWith("/stays", func(w http.ResponseWriter, r *http.Request) {
			hostweb.NoteSession(r.Context(), payload, getenv, fresh)
			_, _ = w.Write([]byte("ok"))
		}, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stays", nil))

		if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("unexpected Set-Cookie for <24h session: %v", got)
		}
	})

	t.Run("logout clearing cookie does not get duplicate refreshed cookie", func(t *testing.T) {
		h := m.wrapWith("/logout", func(w http.ResponseWriter, r *http.Request) {
			hostweb.NoteSession(r.Context(), payload, getenv, aged)
			http.SetCookie(w, session.ClearSessionCookie(true))
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logout", nil))

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("got %d Set-Cookie headers, want 1 (clear only): %v", len(cookies), rec.Header().Values("Set-Cookie"))
		}
		if cookies[0].Name != session.CookieName || cookies[0].Value != "" || cookies[0].MaxAge >= 0 {
			t.Fatalf("expected cleared session cookie, got %+v", cookies[0])
		}
	})

	t.Run("handler replacing session cookie does not get duplicate refreshed cookie", func(t *testing.T) {
		replacement, err := session.IssueSession(secret, 42, 3, session.IssueOptions{Remember: true}, aged)
		if err != nil {
			t.Fatalf("IssueSession: %v", err)
		}
		h := m.wrapWith("/admin/stop-impersonating", func(w http.ResponseWriter, r *http.Request) {
			hostweb.NoteSession(r.Context(), payload, getenv, aged)
			http.SetCookie(w, session.SessionCookie(replacement, true, true))
			http.Redirect(w, r, "/admin/customers", http.StatusSeeOther)
		}, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/stop-impersonating", nil))

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("got %d Set-Cookie headers, want 1: %v", len(cookies), rec.Header().Values("Set-Cookie"))
		}
		if cookies[0].Value != replacement {
			t.Fatalf("handler cookie was overwritten: got %q, want %q", cookies[0].Value, replacement)
		}
	})

	t.Run("empty handler without WriteHeader still refreshes", func(t *testing.T) {
		h := m.wrapWith("/empty", func(_ http.ResponseWriter, r *http.Request) {
			hostweb.NoteSession(r.Context(), payload, getenv, aged)
		}, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/empty", nil))

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != session.CookieName {
			t.Fatalf("expected 1 refreshed session cookie on empty response, got %+v", cookies)
		}
	})
}
