package obs

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "ubyhost-go"

const defaultTraceRatio = 0.10

var safeAttrKeys = map[string]bool{
	"http.request.method":       true,
	"http.route":                true,
	"http.response.status_code": true,
	"db.system":                 true,
	"db.operation":              true,
	"error.type":                true,
}

var safeAttrPrefixes = []string{"ubyhost.", "job.", "ubyport.", "ai."}

// InitTracer installs an OTLP/HTTP exporter when OTEL_EXPORTER_OTLP_ENDPOINT is
// set. When it is empty, no exporter or goroutine is started.
func InitTracer(ctx context.Context, serviceVersion string) (shutdown func(context.Context) error, enabled bool, err error) {
	noop := func(context.Context) error { return nil }
	if strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) == "" {
		return noop, false, nil
	}

	serviceName := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME"))
	if serviceName == "" {
		serviceName = tracerName
	}
	ratio := defaultTraceRatio
	if raw := strings.TrimSpace(os.Getenv("OTEL_TRACES_SAMPLER_ARG")); raw != "" {
		if v, perr := strconv.ParseFloat(raw, 64); perr == nil && v >= 0 && v <= 1 {
			ratio = v
		}
	}

	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return noop, false, fmt.Errorf("otlp http exporter: %w", err)
	}
	scrubbed := NewPIIScrubbingExporter(exp)

	res := resource.NewWithAttributes("",
		attribute.String("service.name", serviceName),
		attribute.String("service.version", serviceVersion),
	)
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(scrubbed),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(NewUbyHostSampler(ratio))),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	TraceIDExtractor = func(ctx context.Context) string {
		if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			return sc.TraceID().String()
		}
		return ""
	}
	return tp.Shutdown, true, nil
}

// NewUbyHostSampler always samples UbyPort and background job spans and head-samples the rest.
func NewUbyHostSampler(httpRatio float64) sdktrace.Sampler {
	return ubyHostSampler{ratio: sdktrace.TraceIDRatioBased(httpRatio)}
}

type ubyHostSampler struct {
	ratio sdktrace.Sampler
}

func (s ubyHostSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if strings.HasPrefix(p.Name, "ubyport.") || strings.HasPrefix(p.Name, "job.") {
		return sdktrace.AlwaysSample().ShouldSample(p)
	}
	return s.ratio.ShouldSample(p)
}

func (s ubyHostSampler) Description() string {
	return "ubyHostSampler"
}

// NewPIIScrubbingExporter drops every span attribute that is not on the safe
// list or whose string value looks like an email, guest token or secret.
func NewPIIScrubbingExporter(inner sdktrace.SpanExporter) sdktrace.SpanExporter {
	return piiScrubbingExporter{inner: inner}
}

type piiScrubbingExporter struct {
	inner sdktrace.SpanExporter
}

func (e piiScrubbingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	out := make([]sdktrace.ReadOnlySpan, 0, len(spans))
	for _, s := range spans {
		out = append(out, scrubbedSpan{ReadOnlySpan: s, attrs: filterAttrs(s.Attributes())})
	}
	return e.inner.ExportSpans(ctx, out)
}

func (e piiScrubbingExporter) Shutdown(ctx context.Context) error {
	return e.inner.Shutdown(ctx)
}

type scrubbedSpan struct {
	sdktrace.ReadOnlySpan
	attrs []attribute.KeyValue
}

func (s scrubbedSpan) Attributes() []attribute.KeyValue {
	return s.attrs
}

func filterAttrs(in []attribute.KeyValue) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(in))
	for _, kv := range in {
		if !isSafeAttrKey(string(kv.Key)) {
			continue
		}
		if kv.Value.Type() == attribute.STRING && looksSensitive(kv.Value.AsString()) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func isSafeAttrKey(key string) bool {
	if safeAttrKeys[key] {
		return true
	}
	for _, p := range safeAttrPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

func looksSensitive(v string) bool {
	return strings.Contains(v, "@") ||
		strings.Contains(v, "/s/") ||
		strings.Contains(v, "Bearer ") ||
		strings.Contains(v, "token=")
}

// ExtractHTTPTrace reads the W3C trace context from request headers into ctx.
func ExtractHTTPTrace(ctx context.Context, h http.Header) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(h))
}

// StartHTTPSpan starts a server span for an HTTP route. The returned func records the status code.
func StartHTTPSpan(ctx context.Context, method, route string) (context.Context, func(status int)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, method+" "+route,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			attribute.String("http.request.method", method),
			attribute.String("http.route", route),
		),
	)
	return ctx, func(status int) {
		span.SetAttributes(attribute.Int("http.response.status_code", status))
		if status >= 500 {
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}
}

// StartDBSpan starts a client span for a database operation.
func StartDBSpan(ctx context.Context, op string) (context.Context, func(err error)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, "db "+op,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("db.system", "postgresql"),
			attribute.String("db.operation", op),
		),
	)
	return ctx, endWithErr(span)
}

// StartJobSpan starts an internal span for a background job.
func StartJobSpan(ctx context.Context, kind string) (context.Context, func(err error)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, "job."+kind,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attribute.String("job.kind", kind)),
	)
	return ctx, endWithErr(span)
}

// StartUbyPortSpan starts a client span for a UbyPort SOAP call.
func StartUbyPortSpan(ctx context.Context, method string) (context.Context, func(err error)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, "ubyport."+method,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("ubyport.op", method)),
	)
	return ctx, endWithErr(span)
}

// StartAISpan starts a client span for an AI Gateway call.
func StartAISpan(ctx context.Context, feature string) (context.Context, func(err error)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, "ai."+feature,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("ai.feature", feature)),
	)
	return ctx, endWithErr(span)
}

func endWithErr(span trace.Span) func(err error) {
	return func(err error) {
		if err != nil {
			span.SetAttributes(attribute.String("error.type", fmt.Sprintf("%T", err)))
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}
}
