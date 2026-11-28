package hostweb

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type timingKey struct{}

// RequestTiming records coarse per-phase durations for the Server-Timing
// header and slow-request logging. It carries no PII or request parameters.
type RequestTiming struct {
	mu       sync.Mutex
	shellMs  float64
	renderMs float64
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
