package authpage

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ratelimit"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

// ErrorPage wraps the HTTP mux with:
//  1. Global per-IP token-bucket rate limiting (configurable via
//     UBYHOST_GLOBAL_RATE_LIMIT_RPS / UBYHOST_GLOBAL_RATE_LIMIT_BURST).
//  2. Panic recovery that logs a PII-free structured error (with trace_id)
//     and turns unhandled panics into HTTP 500 responses.
//  3. Branded HTML error pages for 500 (via error.html) and plain-text/empty
//     400, 403, and 429 responses when the client accepts HTML, without
//     overwriting custom HTML validation pages or JSON API responses.
func ErrorPage(getenv func(string) string, now func() time.Time, hostOf func(*http.Request) *session.Host, next http.Handler) http.Handler {
	limiter := ratelimit.New(ratelimit.ConfigFromEnv(getenv), getenv)
	recovered := recoverPanic(next)
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostweb.WantsHTML(r) {
			recovered.ServeHTTP(w, r)
			return
		}
		rec := &errorBuffer{header: w.Header()}
		recovered.ServeHTTP(rec, r)
		if rec.status == http.StatusInternalServerError {
			var host *session.Host
			if hostOf != nil {
				host = hostOf(r)
			}
			page := &errorBuffer{header: http.Header{}}
			if err := RenderServerError(page, r, Env{Getenv: getenv, Now: now()}, host); err != nil {
				w.Header().Del("Content-Length")
				hostweb.ErrorHTML(w, r, http.StatusInternalServerError)
				return
			}
			for key, values := range page.header {
				if key == "Content-Length" {
					continue
				}
				w.Header()[key] = values
			}
			w.Header().Del("Content-Length")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write(page.body.Bytes())
			return
		}
		if isBrandedPlainError(rec.status, rec.header.Get("Content-Type")) {
			w.Header().Del("Content-Length")
			hostweb.ErrorHTML(w, r, rec.status)
			return
		}
		rec.flush(w)
	})
	return limiter.Middleware(inner)
}

func isBrandedPlainError(status int, contentType string) bool {
	switch status {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusTooManyRequests:
	default:
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	return ct == "" || strings.HasPrefix(ct, "text/plain")
}

type panicWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *panicWriter) WriteHeader(code int) {
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *panicWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

func (w *panicWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Flush forwards to the underlying writer so SSE and other streamed
// responses still leave the origin after each event. Without this,
// recoverPanic hides http.Flusher from the metrics wrapper and Havel
// Copilot events sit in the HTTP buffer until the handler returns.
func (w *panicWriter) Flush() {
	w.wroteHeader = true
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw := &panicWriter{ResponseWriter: w}
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			slog.ErrorContext(r.Context(), "http_panic",
				"method", r.Method,
				"panic", fmt.Sprint(rec),
			)
			if !pw.wroteHeader {
				http.Error(pw, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(pw, r)
	})
}

// errorBuffer keeps a response in memory until it is known whether it failed.
type errorBuffer struct {
	header      http.Header
	status      int
	body        bytes.Buffer
	wroteHeader bool
}

func (b *errorBuffer) Header() http.Header { return b.header }

func (b *errorBuffer) WriteHeader(status int) {
	if !b.wroteHeader {
		b.status = status
		b.wroteHeader = true
	}
}

func (b *errorBuffer) Write(p []byte) (int, error) {
	if !b.wroteHeader {
		b.status = http.StatusOK
		b.wroteHeader = true
	}
	return b.body.Write(p)
}

func (b *errorBuffer) flush(w http.ResponseWriter) {
	if b.wroteHeader {
		w.WriteHeader(b.status)
	}
	_, _ = w.Write(b.body.Bytes())
}
