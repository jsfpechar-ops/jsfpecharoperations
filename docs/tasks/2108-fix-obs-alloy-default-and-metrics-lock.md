# 2108: Fix Alloy empty GRAFANA_TEMPO_URL startup default and /metrics mutex scope

Status: in-progress
Depends on: 2107 | Base commit: 209675f73 | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Prevent Grafana Alloy from failing startup or logging errors when `GRAFANA_TEMPO_URL` is unset (Phase 2 off), and release `m.mu` in `metrics.serve` before serializing `obs.DefaultMetrics` and snapshotting `pgxpool` stats.

## 2. Context

- Review findings from briefs 2105 and 2107:
  1. In `deploy/lightsail/docker-compose.yml`, `GRAFANA_TEMPO_URL: ${GRAFANA_TEMPO_URL:-}` passes an empty string to Alloy's `otelcol.exporter.otlphttp` `endpoint = env("GRAFANA_TEMPO_URL")`, which can fail Alloy config validation on boot and trip `monitoring-watchdog.sh` before Phase 2 is enabled. Using `${GRAFANA_TEMPO_URL:-http://127.0.0.1:1}` gives Alloy a valid URL while zero spans are sent (since `OTEL_EXPORTER_OTLP_ENDPOINT` defaults to empty).
  2. In `go/cmd/ubyhost-web/main.go` (`serve`), `m.mu.Unlock()` currently runs after `obs.DefaultMetrics.WritePrometheus(&b)` and `obs.SnapshotPool(...)` instead of right after reading `m.counts`.
- Both files are >350 lines; use `grep -nF` / `sed -n` and line-bounded edits if the Read/StrReplace hook blocks >350-line files.

## 3. Files

| Path | Action | What |
|---|---|---|
| `deploy/lightsail/docker-compose.yml` | edit | Set `GRAFANA_TEMPO_URL: ${GRAFANA_TEMPO_URL:-http://127.0.0.1:1}` with a one-line comment |
| `go/cmd/ubyhost-web/main.go` | edit | Move `m.mu.Unlock()` before `obs.DefaultMetrics.WritePrometheus(&b)` in `serve` |

No other file may change.

## 4. Steps

### Step 1: Update `deploy/lightsail/docker-compose.yml`

In `alloy` `environment:`, replace:
```yaml
      GRAFANA_TEMPO_URL: ${GRAFANA_TEMPO_URL:-}
```
with:
```yaml
      # Non-routable fallback keeps Alloy's otlphttp config valid while Phase 2 tracing is off.
      GRAFANA_TEMPO_URL: ${GRAFANA_TEMPO_URL:-http://127.0.0.1:1}
```

Command: `grep -n -B1 -A2 "GRAFANA_TEMPO_URL" deploy/lightsail/docker-compose.yml 2>&1 | tail -30`
Commit: `2108 step 1`

### Step 2: Update `go/cmd/ubyhost-web/main.go`

In `func (m *metrics) serve(w http.ResponseWriter, _ *http.Request)` (around lines 250–268), move `m.mu.Unlock()` so it executes immediately after the `for _, k := range keys` loop and BEFORE `obs.DefaultMetrics.WritePrometheus(&b)`:
```go
	for _, k := range keys {
		fmt.Fprintf(&b, "ubyhost_go_http_requests_total{route=\"%s\",code=\"%d\"} %d\n", k.route, k.code, m.counts[k])
	}
	m.mu.Unlock()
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

Command: `cd go && go test -race ./cmd/ubyhost-web -run TestObsWire 2>&1 | tail -30`
Commit: `2108 step 2`

## 5. Do not touch

- Do not touch any file outside §3.

## 6. Commands

```bash
python3 -c "import yaml; yaml.safe_load(open('deploy/lightsail/docker-compose.yml')); print('yaml OK')" 2>&1 | tail -30
cd go && go test -race ./cmd/ubyhost-web -run TestObsWire 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: `yaml OK`, `ok ... cmd/ubyhost-web`, `context lint: OK`.

## 7. Acceptance

- [ ] `docker-compose.yml` defaults `GRAFANA_TEMPO_URL` to `http://127.0.0.1:1` and parses cleanly.
- [ ] `metrics.serve` unlocks `m.mu` before calling `obs.DefaultMetrics.WritePrometheus` and `obs.SnapshotPool`.
- [ ] `go test -race ./cmd/ubyhost-web -run TestObsWire` and `context_lint.py` pass.

## 8. Stop and ask

Stop and write the report if an anchor is missing, a test fails twice, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2108-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `deploy/lightsail/docker-compose.yml`
- `go/cmd/ubyhost-web/main.go`

## Owner steps

None (included in the same branch).
