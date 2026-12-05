package obs

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

type traceSlogHandler struct {
	inner slog.Handler
}

// NewJSONHandler returns a JSON slog.Handler that automatically attaches
// "trace_id" from ctx whenever one is present.
func NewJSONHandler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	return &traceSlogHandler{inner: slog.NewJSONHandler(w, opts)}
}

// NewTextHandler returns a text slog.Handler that automatically attaches
// "trace_id" from ctx whenever one is present.
func NewTextHandler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	return &traceSlogHandler{inner: slog.NewTextHandler(w, opts)}
}

// NewLoggerFromEnv returns a structured slog.Logger configured by format ("json" or "text").
// Defaults to JSON for Grafana Cloud Loki compatibility.
func NewLoggerFromEnv(w io.Writer, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if strings.EqualFold(strings.TrimSpace(format), "text") {
		return slog.New(NewTextHandler(w, opts))
	}
	return slog.New(NewJSONHandler(w, opts))
}

func (h *traceSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *traceSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	if tid := TraceIDFromContext(ctx); tid != "" {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", tid))
	}
	return h.inner.Handle(ctx, r)
}

func (h *traceSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceSlogHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *traceSlogHandler) WithGroup(name string) slog.Handler {
	return &traceSlogHandler{inner: h.inner.WithGroup(name)}
}
