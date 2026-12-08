package authpage

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func TestErrorPageRewritesPlainErrorsForHTML(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}

	cases := []struct {
		name       string
		status     int
		wantSubstr string
	}{
		{"400", http.StatusBadRequest, "Bad request"},
		{"403", http.StatusForbidden, "Access denied"},
		{"429", http.StatusTooManyRequests, "Too many requests"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := ErrorPage(getenv, now, func(*http.Request) *session.Host { return nil }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "raw plain error", tc.status)
			}))
			req := httptest.NewRequest(http.MethodGet, "/restricted", nil)
			req.Header.Set("Accept", "text/html")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("content-type = %q, want text/html", rec.Header().Get("Content-Type"))
			}
			if !strings.Contains(rec.Body.String(), tc.wantSubstr) {
				t.Fatalf("body missing %q: %q", tc.wantSubstr, rec.Body.String())
			}
		})
	}
}

func TestErrorPagePreservesCustomHTMLAndJSON(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}

	t.Run("custom HTML 400 preserved", func(t *testing.T) {
		h := ErrorPage(getenv, now, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("<form>inline validation error</form>"))
		}))
		req := httptest.NewRequest(http.MethodPost, "/properties", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "inline validation error") {
			t.Fatalf("got %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("JSON 403 preserved", func(t *testing.T) {
		h := ErrorPage(getenv, now, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"detail":"Cross-site request rejected."}`))
		}))
		req := httptest.NewRequest(http.MethodPost, "/settings", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Cross-site request rejected.") {
			t.Fatalf("got %d %q", rec.Code, rec.Body.String())
		}
	})
}

func TestErrorPageRecoversPanic(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}

	panicker := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})
	h := ErrorPage(getenv, now, nil, panicker)

	t.Run("HTML browser gets branded 500", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("content-type = %q, want text/html", rec.Header().Get("Content-Type"))
		}
	})

	t.Run("non-HTML client gets plain 500", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("ErrAbortHandler is re-panicked", func(t *testing.T) {
		abortH := ErrorPage(getenv, now, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		defer func() {
			if rec := recover(); rec != http.ErrAbortHandler {
				t.Fatalf("recover = %v, want ErrAbortHandler", rec)
			}
		}()
		abortH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
}

// flushCountWriter counts Flush calls the way the real net/http
// ResponseWriter must receive them for SSE chunks to leave the origin.
type flushCountWriter struct {
	http.ResponseWriter
	flushes int
}

func (w *flushCountWriter) Flush() {
	w.flushes++
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// metricsWrapFlush is the Flush path used by cmd/ubyhost-web's
// statusRecorder: the handler type-asserts Flusher on this wrapper,
// which then type-asserts the outer ErrorPage writer.
type metricsWrapFlush struct {
	http.ResponseWriter
}

func (r *metricsWrapFlush) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func TestErrorPageForwardsFlushForSSE(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}

	h := ErrorPage(getenv, now, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Production: metrics wrap sits inside ErrorPage, so the handler
		// sees a Flusher whose underlying writer is panicWriter.
		rec := &metricsWrapFlush{ResponseWriter: w}
		flusher, ok := any(rec).(http.Flusher)
		if !ok {
			t.Fatal("metrics wrapper is not http.Flusher")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		if _, err := w.Write([]byte("data: {\"type\":\"delta\",\"delta\":\"hi\"}\n\n")); err != nil {
			t.Fatal(err)
		}
		flusher.Flush()
	}))

	req := httptest.NewRequest(http.MethodPost, "/havel/stream", nil)
	req.Header.Set("Accept", "text/event-stream")
	rec := httptest.NewRecorder()
	fc := &flushCountWriter{ResponseWriter: rec}
	h.ServeHTTP(fc, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if fc.flushes == 0 {
		t.Fatal("Flush did not reach the origin writer; SSE events would stay buffered until the handler returns")
	}
	if !strings.Contains(rec.Body.String(), `"type":"delta"`) {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestErrorPagePanicAfterFlushSkipsSecond500(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_GLOBAL_RATE_LIMIT_RPS" {
			return "0"
		}
		return ""
	}

	h := ErrorPage(getenv, now, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = w.Write([]byte("data: chunk\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic("after stream chunk")
	}))

	req := httptest.NewRequest(http.MethodPost, "/havel/stream", nil)
	req.Header.Set("Accept", "text/event-stream")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code == http.StatusInternalServerError {
		t.Fatalf("status = 500 after panic post-flush; must not emit a second error response")
	}
	if !strings.Contains(rec.Body.String(), "data: chunk") {
		t.Fatalf("body = %q, want streamed chunk preserved", rec.Body.String())
	}
}
