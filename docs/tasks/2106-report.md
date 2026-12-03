# 2106 report: OTel tracing phase 2

Status: review
Branch: cursor/otel-observability-phases-1-2-d43a (not pushed, no PR)

## Files changed

- `go/go.mod`, `go/go.sum`: OTel v1.47.0 modules (otel, sdk, otlptracehttp, trace) added.
- `go/internal/obs/otel.go` (new): InitTracer (no-op when endpoint empty), ubyHostSampler, PII-scrubbing exporter, Start*Span helpers, ExtractHTTPTrace.
- `go/internal/obs/otel_test.go` (new): 4 tests.
- `go/cmd/ubyhost-web/main.go`: InitTracer + deferred shutdown, StartSpanFn on SlowQueryTracer, HTTP span and traceparent extraction in wrapWith.
- `go/internal/jobs/queue.go`, `go/internal/ubyport/client.go`, `go/internal/aigateway/gateway.go`: one span each.

## Commands (last lines)

- Step 1 (`go get` of the four modules): exit 0.
- Step 2 `go build ./internal/obs/...`: exit 0.
- Step 3 `go test -race -v ./internal/obs/...`: `ok ... internal/obs 1.017s`, all 4 new tests PASS.
- Step 4 `go test ./internal/obs/... ./internal/jobs/... ./internal/ubyport/... ./internal/aigateway/...`: all ok. `go test ./cmd/ubyhost-web -run TestObsWire`: ok.
- `gofmt -l cmd internal`: clean. `go vet` on changed packages: clean.

## Brief §7 acceptance

- [ ] `go.mod` free of `google.golang.org/grpc`: NOT MET (see Deviations).
- [x] `InitTracer` no-op when endpoint empty (tested).
- [x] `TestPIIScrubbingExporter`, `TestUbyHostSampler`, `TestOTelTraceIDInSlog` pass with `-race`.
- [x] Spans wired into HTTP, pgx, jobs, UbyPort, AI Gateway.

## Deviations

1. Step 1 `go mod tidy` was skipped. Tidy runs before any code imports OTel and drops all the new requirements. Tidy was run after step 2, when `otel.go` imports them.
2. `google.golang.org/grpc v1.83.2` remains as an indirect requirement. `otlptracehttp/internal/otlpconfig` imports grpc packages, so the approved `otlptracehttp` module pulls it in. No `otlptracegrpc` is used. The brief's check `! grep -q grpc go/go.mod` fails for this reason.
3. Scrubber test: the brief lists `http.route="/s/{token}"` as a safe attribute, but §3 drops any value containing `/s/`. The test uses `/dashboard` as the safe route value. The `/s/` value rule was kept as written.
4. Step 2 sampler uses `sdktrace.AlwaysSample()` for `ubyport.*` and `job.submit`, the equivalent of the brief's "RecordAndSample".

## Questions

- Should grpc be accepted as an indirect module given the approved `otlptracehttp` dependency? Or should the owner decision be revised?
- Should `http.route` values containing `/s/` be dropped (current rule) or kept as route templates?

## Owner steps left

- Decide on Question 1 and Question 2 above.
- Pre-existing uncommitted changes in `docs/context/decisions.md` and `docs/tasks/2105-go-obs-wire-phase1.md` were not committed by this run (not part of brief 2106).
- No push and no PR, per instructions.
