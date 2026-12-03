# 2105 report: Wire Phase 1 observability

Status: review | Branch: cursor/otel-observability-phases-1-2-d43a | Executor: Haiku 5.5

## Files changed

- `go/cmd/ubyhost-web/main.go` (step 1): obs import, `metrics` pool fields, `SlowQueryTracer` in `newPoolConfig`, trace ID + HTTP histogram + `http_request` access log in `wrapWith`, `WarnContext` on `slow_request`, histogram and pool metrics on `/metrics`, `obs.NewLoggerFromEnv` in `main`, pools passed in `run`.
- `go/internal/jobs/queue.go` (step 2): per-job `EnsureTraceID`, `ObserveJob`, `InfoContext` on `job run`.
- `go/internal/ubyport/client.go` (step 3): `ObserveUbyPort` deferred in `Post`.
- `go/internal/aigateway/gateway.go` (step 4): `ObserveAI` deferred in `execute`.
- `go/cmd/ubyhost-web/obs_wire_test.go` (step 5, new): 3 tests.
- `docs/tasks/2105-go-obs-wire-phase1.md` (status), `docs/tasks/2105-report.md` (this file).

## Commands (last lines)

- Step 1: `go test ./cmd/ubyhost-web -run 'TestMetrics|TestHealth|TestSlowRequest'` -> `ok ... cmd/ubyhost-web 0.099s`. gofmt and vet clean.
- Step 2: `go test ./internal/jobs/...` -> `ok ... internal/jobs 0.009s`
- Step 3: `go test ./internal/ubyport/...` -> `ok ... internal/ubyport 0.340s`
- Step 4: `go test ./internal/aigateway/...` -> `ok ... internal/aigateway 0.013s`
- Step 5: `go test -v ./cmd/ubyhost-web -run TestObsWire` -> 3x `--- PASS`, `ok ... cmd/ubyhost-web 0.094s`
- Brief §6 block 1: `go test ./internal/obs/... ./internal/jobs/... ./internal/ubyport/... ./internal/aigateway/...` -> all `ok`
- Brief §6 block 2: `go test ./cmd/ubyhost-web -run 'TestObsWire|TestMetrics|TestHealth|TestSlowRequest'` -> `ok`

## Acceptance (§7)

- [x] `main.go`: JSON slog, `SlowQueryTracer`, `trace_id`, HTTP histogram, histogram and pool gauges on `/metrics`.
- [x] `jobs`, `ubyport`, `aigateway` record Phase 1 metrics.
- [x] `TestObsWire*` pass; no raw path or token in logs.
- [x] `go/go.mod` and `go/go.sum` unchanged.

## Deviations

- Step 1 import path: the brief wrote `jsfpecharoperations/go/internal/obs`. The module in `go.mod` is `github.com/jsfpechar-ops/jsfpecharoperations/go`, so that path was used.
- `ubyport.Post` now has named results `(out string, retErr error)`. The brief's `body` name collides with the existing `body` variable at about line 199. `out` avoids touching that code.
- `aigateway.execute` now has named results `(out TurnResponse, retErr error)`, to avoid shadowing the inner `resp` and `err`.
- `ubyport` error label uses `uerr.Kind.Error()`. The brief's `string(uerr.Kind)` does not compile, because `Kind` is an `error`.
- The step 1 test command matched no existing tests (`no tests to run` style pass). The real coverage is the new `TestObsWire*`.
- `/metrics` test calls `m.serve` directly instead of going through the mux, because the mux needs a live pool.
- `main.go` was read with `sed` (Read hook blocked the >350-line file), as the owner allowed.
- Nothing was pushed. No PR opened.

## Questions

None.

## Owner steps left

- Push the branch and open the PR when ready. Brief 2107 is the deploy gate.
