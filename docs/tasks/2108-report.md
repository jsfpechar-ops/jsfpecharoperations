# 2108 report

Status: review
Brief: docs/tasks/2108-fix-obs-alloy-default-and-metrics-lock.md
Branch: cursor/otel-observability-phases-1-2-d43a (no push, no PR)

## Files changed

- `deploy/lightsail/docker-compose.yml`: `GRAFANA_TEMPO_URL` default is now `http://127.0.0.1:1`, with a one-line comment.
- `go/cmd/ubyhost-web/main.go`: `m.mu.Unlock()` moved in `serve` to run right after the request-count loop, before `obs.DefaultMetrics.WritePrometheus` and the pool snapshots.
- `docs/tasks/2108-fix-obs-alloy-default-and-metrics-lock.md`: status set to in-progress, then review.
- `docs/tasks/2108-report.md`: this file.

## Commands (last lines)

1. `python3 -c "import yaml; ...safe_load(...)"`: `yaml OK`
2. `cd go && go test -race ./cmd/ubyhost-web -run TestObsWire -v`:
   ```
   --- PASS: TestObsWireAccessLogHasTraceAndNoRawPath (0.00s)
   --- PASS: TestObsWireMetricsExposesHTTPHistogram (0.00s)
   --- PASS: TestObsWireHealthzNoAccessLog (0.00s)
   PASS
   ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	1.488s
   ```
3. `python3 scripts/context_lint.py`: `context lint: OK` (the WARN lines are pre-existing brief-overlap notices, not failures)

## Section 7 acceptance

- [x] `docker-compose.yml` defaults `GRAFANA_TEMPO_URL` to `http://127.0.0.1:1` and parses cleanly.
- [x] `metrics.serve` unlocks `m.mu` before `obs.DefaultMetrics.WritePrometheus` and `obs.SnapshotPool`.
- [x] `go test -race ./cmd/ubyhost-web -run TestObsWire` and `context_lint.py` pass.

## Deviations

- The Write/StrReplace hook blocked the edit to `docker-compose.yml` (504 lines) and was not used there. Both edits used line-bounded `sed` on the exact anchor line (414 in compose, 267 and 255 in `main.go`), as the brief allows. Each edit was checked by re-reading the lines, and `yaml.safe_load` confirmed the compose file still parses.
- Done: steps 1 to 2. Left: none.

## Questions

None.

## Owner steps left

- Review and merge the branch through the usual PR flow. No push or PR was made by the executor.
