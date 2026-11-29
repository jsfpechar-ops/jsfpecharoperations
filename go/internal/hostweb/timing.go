package hostweb

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type timingKey struct{}

// RequestTiming records coarse per-phase durations for the Server-Timing
// header and slow-request logging, plus the loaded session payload for sliding
// remember-me refresh right before response headers are written. It carries no
// PII or request parameters.
type RequestTiming struct {
	mu             sync.Mutex
	shellMs        float64
	renderMs       float64
	sessionPayload map[string]any
	sessionGetenv  func(string) string
	sessionAt      time.Time
}

// WithRequestTiming attaches a RequestTiming to ctx and returns both.
func WithRequestTiming(ctx context.Context) (context.Context, *RequestTiming) {
	rt := &RequestTiming{}
	return context.WithValue(ctx, timingKey{}, rt), rt
}

// TimingFromContext returns the RequestTiming attached to ctx, or nil.
func TimingFromContext(ctx context.Context) *RequestTiming {
	rt, _ := ctx.Value(timingKey{}).(*RequestTiming)
	return rt
}

// AddShell adds layout shell load duration. Safe to call on a nil receiver.
func (t *RequestTiming) AddShell(d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.shellMs += float64(d.Microseconds()) / 1000.0
	t.mu.Unlock()
}

// AddRender adds template render duration. Safe to call on a nil receiver.
func (t *RequestTiming) AddRender(d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.renderMs += float64(d.Microseconds()) / 1000.0
	t.mu.Unlock()
}

// HeaderValue formats the Server-Timing header value for total request duration.
func (t *RequestTiming) HeaderValue(total time.Duration) string {
	totalMs := float64(total.Microseconds()) / 1000.0
	if t == nil {
		return fmt.Sprintf("app;dur=%.1f", totalMs)
	}
	t.mu.Lock()
	shellMs := t.shellMs
	renderMs := t.renderMs
	t.mu.Unlock()

	var b strings.Builder
	fmt.Fprintf(&b, "app;dur=%.1f", totalMs)
	if shellMs > 0 {
		fmt.Fprintf(&b, ", shell;dur=%.1f", shellMs)
	}
	if renderMs > 0 {
		fmt.Fprintf(&b, ", render;dur=%.1f", renderMs)
	}
	return b.String()
}

// Breakdown returns recorded shell and render durations in milliseconds.
func (t *RequestTiming) Breakdown() (shellMs, renderMs float64) {
	if t == nil {
		return 0, 0
	}
	t.mu.Lock()
	shellMs = t.shellMs
	renderMs = t.renderMs
	t.mu.Unlock()
	return shellMs, renderMs
}

// NoteSession records an authenticated session payload on the request context's
// RequestTiming so middleware can refresh sliding remember-me cookies right
// before headers are written. It is a no-op when ctx has no RequestTiming.
func NoteSession(ctx context.Context, payload map[string]any, getenv func(string) string, at time.Time) {
	rt := TimingFromContext(ctx)
	if rt == nil || payload == nil {
		return
	}
	rt.mu.Lock()
	rt.sessionPayload = payload
	rt.sessionGetenv = getenv
	rt.sessionAt = at
	rt.mu.Unlock()
}

// RefreshSession attaches a refreshed ubyhost_session Set-Cookie header onto
// header when a remember-me session recorded via NoteSession is at least
// session.SessionRefreshAfter old and header does not already set or clear
// ubyhost_session. Safe to call on a nil receiver.
func (t *RequestTiming) RefreshSession(header http.Header) error {
	if t == nil || header == nil {
		return nil
	}
	t.mu.Lock()
	payload := t.sessionPayload
	getenv := t.sessionGetenv
	at := t.sessionAt
	t.mu.Unlock()
	if payload == nil {
		return nil
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if at.IsZero() {
		at = time.Now()
	}
	secret, err := secure.LoadSecret(getenv)
	if err != nil {
		return err
	}
	cookie, err := session.RefreshSession(secret, payload, header, SecureCookies(getenv), at)
	if err != nil || cookie == nil {
		return err
	}
	if v := cookie.String(); v != "" {
		header.Add("Set-Cookie", v)
	}
	return nil
}
