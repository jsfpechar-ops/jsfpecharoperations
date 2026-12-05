package obs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
)

type traceCtxKey struct{}

// TraceContext holds W3C-compatible trace and span identifiers.
type TraceContext struct {
	TraceID string
	SpanID  string
	Sampled bool
}

// TraceIDExtractor allows Phase 2 (OpenTelemetry) to override trace ID lookup
// from ctx when an active OTel span is present.
var TraceIDExtractor func(context.Context) string

// NewTraceID returns a random 16-byte lowercase hex W3C trace ID.
func NewTraceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// NewSpanID returns a random 8-byte lowercase hex W3C span ID.
func NewSpanID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ParseTraceparent parses a W3C traceparent header ("00-<32hex>-<16hex>-<2hex>").
func ParseTraceparent(header string) (TraceContext, bool) {
	parts := strings.Split(strings.TrimSpace(header), "-")
	if len(parts) != 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return TraceContext{}, false
	}
	if !isLowerHex(parts[1]) || !isLowerHex(parts[2]) || !isLowerHex(parts[3]) {
		return TraceContext{}, false
	}
	if isAllZero(parts[1]) || isAllZero(parts[2]) {
		return TraceContext{}, false
	}
	flags, err := hex.DecodeString(parts[3])
	if err != nil || len(flags) != 1 {
		return TraceContext{}, false
	}
	return TraceContext{
		TraceID: parts[1],
		SpanID:  parts[2],
		Sampled: (flags[0] & 0x01) != 0,
	}, true
}

// FormatTraceparent formats a W3C traceparent header value.
func FormatTraceparent(tc TraceContext) string {
	flag := "00"
	if tc.Sampled {
		flag = "01"
	}
	return "00-" + tc.TraceID + "-" + tc.SpanID + "-" + flag
}

// ContextWithTrace attaches tc to ctx.
func ContextWithTrace(ctx context.Context, tc TraceContext) context.Context {
	return context.WithValue(ctx, traceCtxKey{}, tc)
}

// TraceFromContext returns the TraceContext attached to ctx, if any.
func TraceFromContext(ctx context.Context) (TraceContext, bool) {
	if ctx == nil {
		return TraceContext{}, false
	}
	tc, ok := ctx.Value(traceCtxKey{}).(TraceContext)
	return tc, ok
}

// TraceIDFromContext returns the active trace ID (preferring TraceIDExtractor if set).
func TraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if TraceIDExtractor != nil {
		if id := TraceIDExtractor(ctx); id != "" {
			return id
		}
	}
	if tc, ok := TraceFromContext(ctx); ok {
		return tc.TraceID
	}
	return ""
}

// EnsureTraceID extracts a valid W3C traceparent if present or generates a new TraceContext.
func EnsureTraceID(ctx context.Context, traceparent string) (context.Context, TraceContext) {
	if tc, ok := ParseTraceparent(traceparent); ok {
		tc.SpanID = NewSpanID()
		return ContextWithTrace(ctx, tc), tc
	}
	if tc, ok := TraceFromContext(ctx); ok && tc.TraceID != "" {
		return ctx, tc
	}
	tc := TraceContext{
		TraceID: NewTraceID(),
		SpanID:  NewSpanID(),
		Sampled: false,
	}
	return ContextWithTrace(ctx, tc), tc
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isAllZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
