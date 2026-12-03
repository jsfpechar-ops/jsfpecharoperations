# 2105: Wire Phase 1 observability into ubyhost-web, jobs, ubyport, and aigateway

Status: review
Depends on: 2104 | Base commit: 296ebc241 | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Wire `go/internal/obs` into `ubyhost-web`, `jobs/queue.go`, `ubyport/client.go`, and `aigateway/gateway.go` so production emits JSON `slog` with W3C `trace_id`, slow-query warnings without bind args, and Prometheus latency histograms + DB pool gauges on `/metrics`.

## 2. Context

- Depends on `go/internal/obs` from brief 2104.
- Hard rule #2: access logs log only `method`, `route` (matched template, NEVER `r.URL.Path` or query string), `status`, `ms`, and `trace_id` (via context). Skip access log for `/healthz`, `/metrics`, and `/watchdog/metrics` so scrapes do not flood Loki.
- Hard rule #4: zero new dependencies.
- Note: `go/cmd/ubyhost-web/main.go` is >350 lines; use `grep -nF` and line-bounded edits if needed.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/cmd/ubyhost-web/main.go` | edit | JSON slog default, `SlowQueryTracer` on pools, `EnsureTraceID` + HTTP histogram + access log in `wrapWith`, histograms + pool stats on `/metrics` |
| `go/internal/jobs/queue.go` | edit | Per-job `trace_id`, `InfoContext`, `ObserveJob` |
| `go/internal/ubyport/client.go` | edit | `ObserveUbyPort` on `Post` |
| `go/internal/aigateway/gateway.go` | edit | `ObserveAI` on `execute` |
| `go/cmd/ubyhost-web/obs_wire_test.go` | create | Test `/metrics` includes `ubyhost_go_http_request_duration_seconds` and access log has `trace_id` without raw URL path |

No other file may change.

## 4. Steps

### Step 1: Wire `go/cmd/ubyhost-web/main.go`

Add `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"` to imports in `go/cmd/ubyhost-web/main.go`, and make these 5 surgical edits:

1. In `type metrics struct` (around line 42), add optional pool fields:
```go
type metrics struct {
	mu      sync.Mutex
	counts  map[key]int64
	webPool *pgxpool.Pool
	bgPool  *pgxpool.Pool
}
```

2. In `newPoolConfig` (around line 141), before `return cfg, nil`, attach the slow-query tracer:
```go
	cfg.ConnConfig.Tracer = &obs.SlowQueryTracer{Threshold: 200 * time.Millisecond}
	return cfg, nil
```

3. In `wrapWith` (around line 168):
   - Right after `ctx, rt := hostweb.WithRequestTiming(r.Context())`, add:
     ```go
     ctx, _ = obs.EnsureTraceID(ctx, r.Header.Get("traceparent"))
     ```
   - Right after `m.mu.Unlock()`, add:
     ```go
     obs.DefaultMetrics.ObserveHTTP(route, rec.code, dur)
     if logger != nil && route != "/healthz" && route != "/metrics" && route != "/watchdog/metrics" {
         logger.InfoContext(ctx, "http_request",
             "method", r.Method,
             "route", route,
             "status", rec.code,
             "ms", dur.Milliseconds(),
         )
     }
     ```
   - Change `logger.Warn("slow_request", attrs...)` to `logger.WarnContext(ctx, "slow_request", attrs...)`.

4. In `serve` (around line 215), right after `m.mu.Unlock()` and before `w.Header().Set(...)`, add:
```go
	obs.DefaultMetrics.WritePrometheus(&b)
	webSnap, hasWeb := obs.SnapshotPool(m.webPool)
	bgSnap, hasBg := obs.SnapshotPool(m.bgPool)
	if hasWeb || hasBg {
		obs.WritePoolMetricsHeader(&b)
		if hasWeb {
			obs.WritePoolMetrics(&b, "web", webSnap)
		}
		if hasBg {
			obs.WritePoolMetrics(&b, "bg", bgSnap)
		}
	}
```

5. In `main()` (around line 348):
   Replace `slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))` with:
   ```go
   slog.SetDefault(obs.NewLoggerFromEnv(os.Stdout, os.Getenv("UBYHOST_LOG_FORMAT")))
   ```
   And in `run()` (around line 425):
   Replace `m := &metrics{counts: map[key]int64{}}` with:
   ```go
   m := &metrics{counts: map[key]int64{}, webPool: webPool, bgPool: bgPool}
   ```

Command: `cd go && go test ./cmd/ubyhost-web -run 'TestMetrics|TestHealth|TestSlowRequest' 2>&1 | tail -30`
Commit: `2105 step 1`

### Step 2: Wire `go/internal/jobs/queue.go`

Add `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"` to imports.
In `drain` (around line 280):
- Before `start := time.Now()`, add `jobCtx, _ := obs.EnsureTraceID(ctx, "")`.
- Call `rows, runErr := handlers[j.Kind](jobCtx)` instead of `handlers[j.Kind](ctx)`.
- Right after `ms := time.Since(start).Milliseconds()`, add `obs.DefaultMetrics.ObserveJob(j.Kind, runErr == nil, time.Since(start))`.
- Change both `slog.Info("job run", ...)` calls in `drain` to `slog.InfoContext(jobCtx, "job run", ...)`.

Command: `cd go && go test ./internal/jobs/... 2>&1 | tail -30`
Commit: `2105 step 2`

### Step 3: Wire `go/internal/ubyport/client.go`

Add `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"` to imports.
In `func (c *Client) Post(ctx context.Context, method, envelope string) (body string, retErr error)` (around line 131), add at the top of the function:
```go
	start := time.Now()
	defer func() {
		result := "ok"
		if retErr != nil {
			result = "error"
			var uerr *Error
			if errors.As(retErr, &uerr) && uerr.Kind != "" {
				result = string(uerr.Kind)
			}
		}
		obs.DefaultMetrics.ObserveUbyPort(method, result, time.Since(start))
	}()
```
(Import `"errors"` if not already imported.)

Command: `cd go && go test ./internal/ubyport/... 2>&1 | tail -30`
Commit: `2105 step 3`

### Step 4: Wire `go/internal/aigateway/gateway.go`

Add `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs"` and `"time"` (if needed) to imports.
In `func (g *Gateway) execute(ctx context.Context, req TurnRequest, onEvent StreamCallback) (resp TurnResponse, retErr error)` (around line 207), add at the top of the function:
```go
	start := time.Now()
	defer func() {
		obs.DefaultMetrics.ObserveAI(req.Feature, retErr == nil, time.Since(start))
	}()
```

Command: `cd go && go test ./internal/aigateway/... 2>&1 | tail -30`
Commit: `2105 step 4`

### Step 5: Add `go/cmd/ubyhost-web/obs_wire_test.go`

Create `go/cmd/ubyhost-web/obs_wire_test.go` with tests verifying:
1. A wrapped handler emits a JSON `http_request` log line containing `"trace_id"` (matching incoming W3C `traceparent` when supplied) and `"route":"/s/{token}"`, and does **not** contain the secret token value from `r.URL.Path` (e.g. `/s/secret-guest-token-999`).
2. `GET /metrics` returns `200` and includes `ubyhost_go_http_request_duration_seconds_bucket` and `ubyhost_go_http_request_duration_seconds_count`.
3. `GET /healthz` does not emit an `http_request` access log line.

Command: `cd go && go test -v ./cmd/ubyhost-web -run TestObsWire 2>&1 | tail -30`
Commit: `2105 step 5`

## 5. Do not touch

- Do not touch `go/go.mod`, `go/go.sum`, `App/`, or any file outside §3.
- Never log `r.URL.Path`, `r.URL.RawQuery`, or headers.

## 6. Commands

```bash
cd go && go test ./internal/obs/... ./internal/jobs/... ./internal/ubyport/... ./internal/aigateway/... 2>&1 | tail -30
cd go && go test ./cmd/ubyhost-web -run 'TestObsWire|TestMetrics|TestHealth|TestSlowRequest' 2>&1 | tail -30
```

Expected: `ok` on all packages, 0 failures.

## 7. Acceptance

- [ ] `main.go` uses JSON slog, attaches `SlowQueryTracer`, propagates `trace_id`, records HTTP latency histograms, and exports histograms + pool gauges on `/metrics`.
- [ ] `jobs/queue.go`, `ubyport/client.go`, and `aigateway/gateway.go` record Phase 1 metrics.
- [ ] `TestObsWire*` passes and proves no raw path/token leaks into access logs.
- [ ] `go/go.mod` unchanged.

## 8. Stop and ask

Stop and write the report if an anchor is missing, a test fails twice, a new dependency is needed, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2105-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/main.go` (access log PII safety, metrics format)
- `go/internal/ubyport/client.go` (named return must not alter error semantics)

## Owner steps

None (deployable after brief 2107).
