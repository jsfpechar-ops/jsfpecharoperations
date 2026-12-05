package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestInitTracerDisabledWhenUnset(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	shutdown, enabled, err := InitTracer(context.Background(), "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if enabled {
		t.Fatal("tracer must be disabled when endpoint is empty")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestUbyHostSampler(t *testing.T) {
	s := NewUbyHostSampler(0.0)
	tid := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	cases := map[string]bool{
		"ubyport.Submit": true,
		"job.submit":     true,
		"job.ical":       true,
		"job.deadlines":  true,
		"GET /dashboard": false,
	}
	for name, want := range cases {
		res := s.ShouldSample(sdktrace.SamplingParameters{
			ParentContext: context.Background(),
			TraceID:       tid,
			Name:          name,
		})
		got := res.Decision == sdktrace.RecordAndSample
		if got != want {
			t.Errorf("sampler(%q) sampled=%v, want %v", name, got, want)
		}
	}
}

func TestPIIScrubbingExporter(t *testing.T) {
	mem := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(NewPIIScrubbingExporter(mem)),
	)
	_, span := tp.Tracer("test").Start(context.Background(), "probe")
	span.SetAttributes(
		attribute.String("http.route", "/dashboard"),
		attribute.String("ubyhost.ok", "1"),
		attribute.String("user.email", "guest@example.com"),
		attribute.String("http.url", "/s/secret123"),
		attribute.String("ubyhost.note", "guest@example.com"),
		attribute.String("ubyhost.path", "/s/secret123"),
		attribute.String("db.statement", "SELECT * FROM guests WHERE passport = 'P99887766'"),
	)
	span.End()
	stubs := mem.GetSpans()
	if len(stubs) != 1 {
		t.Fatalf("want 1 exported span, got %d", len(stubs))
	}
	got := map[string]string{}
	for _, kv := range stubs[0].Attributes {
		got[string(kv.Key)] = kv.Value.Emit()
	}
	for _, forbidden := range []string{"user.email", "http.url", "ubyhost.note", "ubyhost.path", "db.statement"} {
		if _, ok := got[forbidden]; ok {
			t.Errorf("attribute %q must be dropped", forbidden)
		}
	}
	if got["http.route"] != "/dashboard" || got["ubyhost.ok"] != "1" {
		t.Errorf("safe attributes missing: %v", got)
	}
	for k, v := range got {
		for _, secret := range []string{"guest@example.com", "secret123", "P99887766"} {
			if strings.Contains(k+v, secret) {
				t.Errorf("secret %q leaked via %s", secret, k)
			}
		}
	}
}

func TestOTelTraceIDInSlog(t *testing.T) {
	mem := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(mem))
	prevProvider := otel.GetTracerProvider()
	prevExtractor := TraceIDExtractor
	otel.SetTracerProvider(tp)
	TraceIDExtractor = func(ctx context.Context) string {
		if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			return sc.TraceID().String()
		}
		return ""
	}
	t.Cleanup(func() {
		otel.SetTracerProvider(prevProvider)
		TraceIDExtractor = prevExtractor
	})

	var buf bytes.Buffer
	logger := slog.New(NewJSONHandler(&buf, nil))
	ctx, endSpan := StartHTTPSpan(context.Background(), "GET", "/dashboard")
	logger.InfoContext(ctx, "request")
	endSpan(200)

	spans := mem.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("want 1 span, got %d", len(spans))
	}
	wantTID := spans[0].SpanContext.TraceID().String()

	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &line); err != nil {
		t.Fatalf("log not JSON: %v (%q)", err, buf.String())
	}
	if line["trace_id"] != wantTID {
		t.Errorf("trace_id = %v, want %s", line["trace_id"], wantTID)
	}
}
