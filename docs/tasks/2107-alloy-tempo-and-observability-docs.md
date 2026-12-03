# 2107: Alloy OTLP/Tempo pipeline, Compose env wiring, and observability docs

Status: in-progress
Depends on: 2106 | Base commit: 296ebc241 | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Wire the Grafana Alloy OTLP/HTTP receiver → Grafana Cloud Tempo pipeline in `deploy/lightsail/`, expose the opt-in `OTEL_*` and `GRAFANA_TEMPO_*` env vars in Compose and `.env.example`, and update `docs/OBSERVABILITY.md` and `docs/context/architecture.md` to cover Phases 1 and 2.

## 2. Context

- `ubyhost-go` and `alloy` both share the compose-internal `web` network (`ubyhost-web`). Never expose port 4318 on the host (`ports:`); only listen inside the container network.
- Tracing is opt-in: `OTEL_EXPORTER_OTLP_ENDPOINT` defaults to empty so nothing is exported until the owner sets `OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy:4318` and fills `GRAFANA_TEMPO_*` in `deploy/lightsail/.env`.
- Note: `deploy/lightsail/docker-compose.yml` is 497 lines (>350-line read hook), so inspect target sections with `grep -nF` / `sed -n` and apply line-bounded edits.

## 3. Files

| Path | Action | What |
|---|---|---|
| `deploy/lightsail/monitoring/config.alloy` | edit | Add `otelcol.receiver.otlp` (HTTP :4318) -> `otelcol.processor.batch` -> `otelcol.exporter.otlphttp` with `otelcol.auth.basic` for Grafana Cloud Tempo |
| `deploy/lightsail/docker-compose.yml` | edit | Add `OTEL_*` + `UBYHOST_LOG_FORMAT` env pass-through to `ubyhost-go` (and `ubyhost-go-b` if present); add `GRAFANA_TEMPO_*` env pass-through to `alloy` |
| `deploy/lightsail/.env.example` | edit | Document `UBYHOST_LOG_FORMAT`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_TRACES_SAMPLER_ARG`, `GRAFANA_TEMPO_URL`, `GRAFANA_TEMPO_USER`, `GRAFANA_TEMPO_TOKEN`, and `UBYHOST_GO_MEM=256m` note |
| `docs/OBSERVABILITY.md` | edit | Document Phase 1 (JSON slog + `trace_id`, slow-query logs, histograms, DB pool gauges) and Phase 2 (opt-in OTLP/HTTP -> Alloy -> Tempo, sampling, PII-scrubbing boundary, owner setup) |
| `docs/context/architecture.md` | edit | Add `go/internal/obs/` to the Go port row in the code map |

No other file may change.

## 4. Steps

### Step 1: Update `deploy/lightsail/monitoring/config.alloy`

Append this OTLP/HTTP -> Grafana Cloud Tempo pipeline to the end of `deploy/lightsail/monitoring/config.alloy`:

```hcl
// Phase 2 OpenTelemetry tracing (brief 2106/2107): compose-internal OTLP/HTTP
// receiver (no host port) -> batch -> Grafana Cloud Tempo.
// Opt-in: ubyhost-go only sends spans when OTEL_EXPORTER_OTLP_ENDPOINT is set.
otelcol.receiver.otlp "ubyhost" {
  http {
    endpoint = "0.0.0.0:4318"
  }
  output {
    traces = [otelcol.processor.batch.ubyhost.input]
  }
}

otelcol.processor.batch "ubyhost" {
  timeout          = "5s"
  send_batch_size  = 256
  output {
    traces = [otelcol.exporter.otlphttp.grafanacloud.input]
  }
}

otelcol.auth.basic "tempo" {
  username = env("GRAFANA_TEMPO_USER")
  password = env("GRAFANA_TEMPO_TOKEN")
}

otelcol.exporter.otlphttp "grafanacloud" {
  client {
    endpoint = env("GRAFANA_TEMPO_URL")
    auth     = otelcol.auth.basic.tempo.handler
  }
}
```

Command: `grep -n "otelcol.receiver.otlp" deploy/lightsail/monitoring/config.alloy 2>&1 | tail -30`
Commit: `2107 step 1`

### Step 2: Update `deploy/lightsail/docker-compose.yml`

1. In `ubyhost-go` `environment:` (and `ubyhost-go-b` if it has its own `environment:` block rather than YAML anchor), add:
```yaml
      UBYHOST_LOG_FORMAT: ${UBYHOST_LOG_FORMAT:-json}
      OTEL_EXPORTER_OTLP_ENDPOINT: ${OTEL_EXPORTER_OTLP_ENDPOINT:-}
      OTEL_TRACES_SAMPLER_ARG: ${OTEL_TRACES_SAMPLER_ARG:-0.10}
      OTEL_SERVICE_NAME: ${OTEL_SERVICE_NAME:-ubyhost-go}
```
2. In `alloy` `environment:` (around line 404), right after `GRAFANA_LOKI_TOKEN: ${GRAFANA_LOKI_TOKEN:-}`, add:
```yaml
      GRAFANA_TEMPO_URL: ${GRAFANA_TEMPO_URL:-}
      GRAFANA_TEMPO_USER: ${GRAFANA_TEMPO_USER:-}
      GRAFANA_TEMPO_TOKEN: ${GRAFANA_TEMPO_TOKEN:-}
```
Do NOT add any host `ports:` to `alloy` or `ubyhost-go`.

Command: `grep -nE "OTEL_EXPORTER_OTLP_ENDPOINT|GRAFANA_TEMPO_URL" deploy/lightsail/docker-compose.yml 2>&1 | tail -30`
Commit: `2107 step 2`

### Step 3: Update `deploy/lightsail/.env.example`

Right after `GRAFANA_LOKI_TOKEN=` (around line 186), add:
```env
# Optional Phase 2 OpenTelemetry tracing (briefs 2106/2107; Grafana Cloud Tempo).
# Leave OTEL_EXPORTER_OTLP_ENDPOINT blank to keep tracing off (zero overhead).
# To enable: set OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy:4318, fill GRAFANA_TEMPO_*,
# and consider bumping UBYHOST_GO_MEM=256m / UBYHOST_GO_MEMLIMIT=200MiB.
UBYHOST_LOG_FORMAT=json
OTEL_EXPORTER_OTLP_ENDPOINT=
OTEL_TRACES_SAMPLER_ARG=0.10
GRAFANA_TEMPO_URL=
GRAFANA_TEMPO_USER=
GRAFANA_TEMPO_TOKEN=
```

Command: `grep -nE "OTEL_EXPORTER_OTLP_ENDPOINT|GRAFANA_TEMPO_URL" deploy/lightsail/.env.example 2>&1 | tail -30`
Commit: `2107 step 3`

### Step 4: Update `docs/OBSERVABILITY.md` and `docs/context/architecture.md`

1. In `docs/OBSERVABILITY.md`:
   - Update the `ubyhost-go` row in the top table and the `### Go app (job ubyhost-go)` section to document the new Phase 1 metrics:
     - `ubyhost_go_http_request_duration_seconds` (histogram by `{route,code}`)
     - `ubyhost_go_ubyport_calls_total{op,result}` & `ubyhost_go_ubyport_duration_seconds{op}`
     - `ubyhost_go_job_runs_total{kind,ok}` & `ubyhost_go_job_duration_seconds{kind}`
     - `ubyhost_go_ai_calls_total{feature,ok}` & `ubyhost_go_ai_duration_seconds{feature}`
     - `ubyhost_go_db_pool_{acquired,idle,total,max}_conns{pool}` & `ubyhost_go_db_pool_empty_acquire_total{pool}`
   - Update `### Logs (Loki)` to note that `ubyhost-go` emits JSON `slog` (`UBYHOST_LOG_FORMAT=json` default) with W3C `trace_id`, route templates only (never raw paths/tokens), and `slow_query` warnings (>=200ms) with SQL verb+table only (never bind args).
   - Add a `## Distributed tracing (OpenTelemetry -> Alloy -> Grafana Cloud Tempo)` section explaining:
     - Opt-in via `OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy:4318` + `GRAFANA_TEMPO_{URL,USER,TOKEN}` in `deploy/lightsail/.env`.
     - Sampling: `ubyport.*` and `job.submit` always sampled; routine HTTP head-sampled at `OTEL_TRACES_SAMPLER_ARG` (default `0.10`).
     - Privacy boundary: `NewPIIScrubbingExporter` enforces an attribute allowlist and drops any value containing `@`, `/s/`, `Bearer `, or `token=`; SQL bind args and raw URL paths are never recorded. Grafana Labs is already a listed ROPA subprocessor; set Tempo retention to 7–14 days.
     - Resource note: bump `UBYHOST_GO_MEM=256m` / `UBYHOST_GO_MEMLIMIT=200MiB` when enabling OTel.
2. In `docs/context/architecture.md`:
   - Add `go/internal/obs/` (`trace_id`, JSON `slog`, `pgx` slow-query tracer, Prometheus histograms/pool gauges, opt-in OTel OTLP/HTTP) to the `Go port (G1)` row in the Code map table.

Command: `python3 scripts/context_lint.py 2>&1 | tail -30`
Commit: `2107 step 4`

## 5. Do not touch

- Do NOT touch `App/` or any Go source files.
- Do NOT expose port 4318 publicly in `docker-compose.yml`.

## 6. Commands

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `config.alloy` has the OTLP/HTTP -> batch -> Tempo pipeline.
- [ ] `docker-compose.yml` passes `OTEL_*` to Go slots and `GRAFANA_TEMPO_*` to `alloy` without exposing host ports.
- [ ] `.env.example` documents all new env vars.
- [ ] `docs/OBSERVABILITY.md` and `docs/context/architecture.md` are updated and `context_lint.py` passes.

## 8. Stop and ask

Stop and write the report if an anchor is missing, `context_lint.py` fails twice, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2107-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `deploy/lightsail/docker-compose.yml` (YAML validity, no host port exposure)
- `deploy/lightsail/monitoring/config.alloy` (Alloy River syntax)

## Owner steps

1. In Grafana Cloud (EU stack) → Connections → OpenTelemetry / Tempo, copy the OTLP HTTP URL, username, and API token.
2. On the Lightsail server, edit `/opt/ubyhost/deploy/lightsail/.env`:
   - Set `GRAFANA_TEMPO_URL`, `GRAFANA_TEMPO_USER`, `GRAFANA_TEMPO_TOKEN`
   - Set `OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy:4318`
   - Optional: set `UBYHOST_GO_MEM=256m` and `UBYHOST_GO_MEMLIMIT=200MiB`
3. Run `./scripts/deploy.sh` (or `docker compose --profile monitoring --profile go up -d`).
4. In Grafana → Explore → Tempo, confirm traces arrive for `service.name="ubyhost-go"` and click a `trace_id` in Loki to jump directly to its trace.
