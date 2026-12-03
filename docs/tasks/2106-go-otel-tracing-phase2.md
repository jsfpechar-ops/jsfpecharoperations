# 2106: Selective OpenTelemetry tracing via OTLP/HTTP (Phase 2)

Status: review
Depends on: 2105 | Base commit: 296ebc241 | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Add opt-in OpenTelemetry distributed tracing to `ubyhost-go` over OTLP/HTTP (never gRPC), with a custom sampler (always sample `submit`/`ubyport.*` and sampled parents; head-sample routine HTTP traffic), a PII-scrubbing span processor, Loki `trace_id` correlation, and manual spans on HTTP routes, `pgx` queries, background jobs, UbyPort SOAP, and AI Gateway calls.

## 2. Context

- Owner `[dep]` decision recorded in `docs/context/decisions.md` (2026-12-03): `go.opentelemetry.io/otel`, `go.opentelemetry.io/otel/sdk`, `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp`, `go.opentelemetry.io/otel/trace`. **NEVER** add `otlptracegrpc` or `google.golang.org/grpc`.
- Opt-in: when `OTEL_EXPORTER_OTLP_ENDPOINT` is empty, `obs.InitTracer` installs no exporter, returns `enabled=false, nil`, and leaves zero background goroutines running.
- Hard rule #2 (Privacy first): never attach raw URL paths, query strings, emails, guest tokens, passport numbers, or SQL bind args to spans. A span exporter wrapper must scrub/drop any attribute whose key is not on a safe prefix/allowlist OR whose value matches email/token patterns.
- `obs.TraceIDExtractor` (already in `go/internal/obs/trace.go`) and `SlowQueryTracer.StartSpanFn` (already in `go/internal/obs/pgx_tracer.go`) are the pre-built Phase 2 hooks.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/go.mod` | edit | Add `go.opentelemetry.io/otel`, `otel/sdk`, `otlptracehttp`, `otel/trace` (NO gRPC) |
| `go/go.sum` | edit | Updated by `go get` / `go mod tidy` |
| `go/internal/obs/otel.go` | create | `InitTracer`, `StartSpan`, `RecordError`, custom sampler, PII-scrubbing exporter wrapper, W3C propagator + `TraceIDExtractor` wiring |
| `go/internal/obs/otel_test.go` | create | In-memory exporter tests: span creation, `slog` trace_id correlation, sampler rules, PII scrubbing proof |
| `go/cmd/ubyhost-web/main.go` | edit | Call `obs.InitTracer` in `run()` with deferred shutdown; wire `StartSpanFn` on `SlowQueryTracer`; start HTTP span in `wrapWith` |
| `go/internal/jobs/queue.go` | edit | Start `job.<kind>` span in `drain` |
| `go/internal/ubyport/client.go` | edit | Start `ubyport.<method>` span in `Post` |
| `go/internal/aigateway/gateway.go` | edit | Start `ai.<feature>` span in `execute` |

No other file may change.

## 4. Steps

### Step 1: Add OpenTelemetry OTLP/HTTP dependencies to `go/go.mod`

Run from `go/`:
```bash
cd go && go get go.opentelemetry.io/otel@latest go.opentelemetry.io/otel/sdk@latest go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp@latest go.opentelemetry.io/otel/trace@latest && go mod tidy 2>&1 | tail -30
```
Verify `google.golang.org/grpc` is NOT in `go/go.mod` (`! grep -q 'google.golang.org/grpc' go/go.mod`).
Commit: `2106 step 1`

### Step 2: Create `go/internal/obs/otel.go`

Create `go/internal/obs/otel.go` implementing:
1. `const tracerName = "ubyhost-go"`.
2. `InitTracer(ctx context.Context, serviceVersion string) (shutdown func(context.Context) error, enabled bool, err error)`:
   - Reads `OTEL_EXPORTER_OTLP_ENDPOINT` (trimmed). If empty, returns `func(context.Context) error { return nil }, false, nil`.
   - Reads `OTEL_SERVICE_NAME` (default `"ubyhost-go"`), `OTEL_TRACES_SAMPLER_ARG` (float64 in `[0,1]`, default `0.10`).
   - Builds `otlptracehttp.New(ctx)` (respects standard `OTEL_EXPORTER_OTLP_*` env vars including insecure/headers/endpoint).
   - Wraps exporter with `NewPIIScrubbingExporter(exp)` so every exported span has attributes scrubbed before leaving the process.
   - Builds `sdktrace.NewTracerProvider` with:
     - `sdktrace.WithBatcher(scrubbedExp)`
     - `sdktrace.WithResource(resource.NewWithAttributes(semconv.SchemaURL, semconv.ServiceName(serviceName), semconv.ServiceVersion(serviceVersion)))`
     - `sdktrace.WithSampler(sdktrace.ParentBased(NewUbyHostSampler(ratio)))`
   - Calls `otel.SetTracerProvider(tp)` and `otel.SetTextMapPropagator(propagation.TraceContext{})`.
   - Sets `TraceIDExtractor` to return `sc.TraceID().String()` when `trace.SpanContextFromContext(ctx).IsValid()`.
   - Returns `tp.Shutdown, true, nil`.
3. `NewUbyHostSampler(httpRatio float64) sdktrace.Sampler`:
   - Always returns `sdktrace.RecordAndSample` when `p.Name` starts with `"ubyport."` or equals `"job.submit"`.
   - Otherwise delegates to `sdktrace.TraceIDRatioBased(httpRatio)`.
4. `NewPIIScrubbingExporter(inner sdktrace.SpanExporter) sdktrace.SpanExporter`:
   - Implements `ExportSpans(ctx, spans)` and `Shutdown(ctx)`.
   - Copies/wraps each `ReadOnlySpan` so its `Attributes()` returns ONLY attributes whose key is in an explicit safe set or prefix (`http.request.method`, `http.route`, `http.response.status_code`, `db.system`, `db.operation`, `ubyhost.*`, `job.*`, `ubyport.*`, `ai.*`, `error.type`) AND whose string value does NOT contain `@` (emails), `/s/` (guest link tokens), or `Bearer ` / `token=` (secrets). Any disallowed attribute is dropped.
5. Helper functions for callers (so callers do NOT import `go.opentelemetry.io/otel` directly):
   - `ExtractHTTPTrace(ctx context.Context, h http.Header) context.Context` (uses `otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(h))`).
   - `StartHTTPSpan(ctx context.Context, method, route string) (context.Context, func(status int))`: starts a `SpanKindServer` span named `method + " " + route` with `http.request.method` and `http.route`; end func sets `http.response.status_code` and marks span status `codes.Error` when `status >= 500`, then calls `span.End()`.
   - `StartDBSpan(ctx context.Context, op string) (context.Context, func(err error))`: starts a `SpanKindClient` span named `"db " + op` with `db.system="postgresql"`, `db.operation=op`; end func records `error.type` (type name only, never raw error string with PII) and sets `codes.Error` if `err != nil`, then `span.End()`.
   - `StartJobSpan(ctx context.Context, kind string) (context.Context, func(err error))`: starts a `SpanKindInternal` span named `"job." + kind` with `job.kind=kind`; end func sets `error.type` + `codes.Error` on error, then `span.End()`.
   - `StartUbyPortSpan(ctx context.Context, method string) (context.Context, func(err error))`: starts a `SpanKindClient` span named `"ubyport." + method` with `ubyport.op=method`; end func sets `error.type` + `codes.Error` on error, then `span.End()`.
   - `StartAISpan(ctx context.Context, feature string) (context.Context, func(err error))`: starts a `SpanKindClient` span named `"ai." + feature` with `ai.feature=feature`; end func sets `error.type` + `codes.Error` on error, then `span.End()`.

Command: `cd go && go build ./internal/obs/... 2>&1 | tail -30`
Commit: `2106 step 2`

### Step 3: Create `go/internal/obs/otel_test.go`

Create `go/internal/obs/otel_test.go` using `go.opentelemetry.io/otel/sdk/trace/tracetest`:
1. `TestInitTracerDisabledWhenUnset`: with `OTEL_EXPORTER_OTLP_ENDPOINT=""`, `InitTracer` returns `enabled=false, err=nil` and shutdown returns nil.
2. `TestUbyHostSampler`: verifies `ubyport.Submit` and `job.submit` are always sampled even when `httpRatio == 0.0`, while `GET /dashboard` is dropped at `0.0`.
3. `TestPIIScrubbingExporter`: exports a span carrying safe attributes (`http.route="/s/{token}"`, `ubyhost.ok="1"`) plus unsafe attributes (`user.email="guest@example.com"`, `http.url="/s/secret123"`, `ubyhost.note="guest@example.com"`, `ubyhost.path="/s/secret123"`, `db.statement="SELECT ... 'P99887766'"`); asserts the inner `tracetest.InMemoryExporter` receives ONLY the safe attributes and ZERO strings containing `guest@example.com`, `secret123`, or `P99887766`.
4. `TestOTelTraceIDInSlog`: installs a `TracerProvider` with `tracetest.NewInMemoryExporter()` and `TraceIDExtractor`, starts an HTTP span via `StartHTTPSpan`, logs via `obs.NewJSONHandler`, and asserts the JSON log `"trace_id"` equals the exported span's `SpanContext.TraceID().String()`.

Command: `cd go && go test -race -v ./internal/obs/... 2>&1 | tail -30`
Commit: `2106 step 3`

### Step 4: Wire spans into `main.go`, `jobs/queue.go`, `ubyport/client.go`, and `aigateway/gateway.go`

1. `go/cmd/ubyhost-web/main.go`:
   - In `run()`, right after `ctx, stop := signal.NotifyContext(...)`:
     ```go
     otelShutdown, otelOn, otelErr := obs.InitTracer(ctx, "1.1.0")
     if otelErr != nil {
         slog.Warn("otel tracer init failed; continuing without tracing", "error", otelErr.Error())
     } else if otelOn {
         defer func() {
             shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
             defer cancel()
             _ = otelShutdown(shutCtx)
         }()
         slog.Info("otel tracing enabled")
     }
     ```
   - In `newPoolConfig`: set `StartSpanFn: obs.StartDBSpan` on `&obs.SlowQueryTracer{Threshold: 200 * time.Millisecond, StartSpanFn: obs.StartDBSpan}`.
   - In `wrapWith`:
     - Extract W3C traceparent via `ctx = obs.ExtractHTTPTrace(ctx, r.Header)` before `obs.EnsureTraceID`.
     - If `route != "/healthz" && route != "/metrics" && route != "/watchdog/metrics"`, start span via `var endSpan func(int); ctx, endSpan = obs.StartHTTPSpan(ctx, r.Method, route)` and call `endSpan(rec.code)` right after `rec.writeHeaderOnce()`.
2. `go/internal/jobs/queue.go`:
   - In `drain`, right after `jobCtx, _ := obs.EnsureTraceID(ctx, "")`, add `jobCtx, endSpan := obs.StartJobSpan(jobCtx, j.Kind)` and call `endSpan(runErr)` right after `handlers[j.Kind](jobCtx)` returns.
3. `go/internal/ubyport/client.go`:
   - In `Post`, at the top before `defer`, add `ctx, endSpan := obs.StartUbyPortSpan(ctx, method)` and call `endSpan(retErr)` inside the existing `defer`.
4. `go/internal/aigateway/gateway.go`:
   - In `execute`, at the top before `defer`, add `ctx, endSpan := obs.StartAISpan(ctx, req.Feature)` and call `endSpan(retErr)` inside the existing `defer`.

Command: `cd go && go test ./internal/obs/... ./internal/jobs/... ./internal/ubyport/... ./internal/aigateway/... && go test ./cmd/ubyhost-web -run TestObsWire 2>&1 | tail -30`
Commit: `2106 step 4`

## 5. Do not touch

- Do NOT add `google.golang.org/grpc` or `otlptracegrpc`.
- Do NOT touch `App/` or any file outside §3.

## 6. Commands

```bash
! grep -q 'google.golang.org/grpc' go/go.mod && echo "no-grpc OK"
cd go && go test -race ./internal/obs/... ./internal/jobs/... ./internal/ubyport/... ./internal/aigateway/... 2>&1 | tail -30
cd go && go test ./cmd/ubyhost-web -run TestObsWire 2>&1 | tail -30
```

Expected: `no-grpc OK`, all tests `ok` with 0 failures.

## 7. Acceptance

- [ ] `go/go.mod` includes `go.opentelemetry.io/otel*` + `otlptracehttp` and does NOT include `google.golang.org/grpc`.
- [ ] `InitTracer` is a clean no-op when `OTEL_EXPORTER_OTLP_ENDPOINT` is empty.
- [ ] `TestPIIScrubbingExporter`, `TestUbyHostSampler`, and `TestOTelTraceIDInSlog` pass with `-race`.
- [ ] Spans are wired into HTTP, `pgx`, jobs, UbyPort, and AI Gateway.

## 8. Stop and ask

Stop and write the report if a test fails twice, gRPC gets pulled in unexpectedly, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2106-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `go/go.mod` (verify no gRPC)
- `go/internal/obs/otel.go` (PII scrubbing + opt-in no-op behavior)
- `go/cmd/ubyhost-web/main.go` (graceful shutdown + span lifecycle)

## Owner steps

Configured and deployed via brief 2107.
