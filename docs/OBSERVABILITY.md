# Observability: logs and metrics (Grafana Cloud)

Production runs three opt-in containers (deploy/lightsail/docker-compose.yml,
profile "monitoring"): alloy, node-exporter, cadvisor.

| Container | Sends | Where |
|---|---|---|
| alloy | every compose container's log lines | Grafana Cloud Loki |
| node-exporter | host CPU, memory, disk | Grafana Cloud Prometheus |
| cadvisor | per-container CPU, memory | Grafana Cloud Prometheus |
| ubyhost-go / ubyhost-go-b (active + idle slots) | `ubyhost_go_up`, HTTP counter and latency histogram per route template and status code, UbyPort, job, AI and DB-pool metrics (`/metrics` on :8081; Caddy answers 404 to the world) | Grafana Cloud Prometheus, job `ubyhost-go` |

Both Go slots are scraped under job `ubyhost-go`; the idle slot is stopped during blue/green deploy, so `up == 0` for that target is normal.

## Privacy boundary

Log lines are exactly the lines the containers already write today (OPS-3:
PII-free, route templates only) plus the numeric host id on the access line
(brief 0426, owner decision). No guest data, no tokens, no query strings
ever reach Grafana Cloud. Grafana Labs is listed in the ROPA as a
subprocessor.

## Setup (owner, once)

1. grafana.com → free account → create the stack in the EU region.
2. Connections → copy the Prometheus URL/username/token and the Loki
   URL/username/token.
3. deploy/lightsail/.env: fill the GRAFANA_* values, keep
   COMPOSE_PROFILES=monitoring.
4. Run ./scripts/deploy.sh.
5. Grafana → Explore → Loki: `{container=~"ubyhost-ubyhost-go.*"}` must show JSON
   `slog` lines; Prometheus: `up` must be 1 for the `node`, `cadvisor` and
   `ubyhost-go` jobs (at least one live Go slot).

## Watchdog (who watches the watchman?)

`deploy/lightsail/scripts/monitoring-watchdog.sh` is a tiny cron-side script
that checks the monitoring stack itself every 15 minutes:

1. alloy, node-exporter and cadvisor containers are running;
2. Grafana Cloud Prometheus answers the `up` query with the `node`, `cadvisor`
   and `ubyhost-go` series (remote-write is arriving, not just containers being
   up), and at least one `ubyhost-go` slot is up;
3. no `level=error` lines in alloy's log over the last 15 minutes
   (catches 401/404 auth or URL regressions early).

Prints one line per check and prints no tokens. Exit 0 = healthy.
With `UBYHOST_HEARTBEAT_MONITORING_URL` set (healthchecks.io or anything
with the same ping semantics) it pings the URL on success and `<url>/fail`
on any failure, so a dead monitoring stack emails you instead of going
quietly unnoticed. Cron line on the server:

    */15 * * * * cd /opt/ubyhost/deploy/lightsail && ./scripts/monitoring-watchdog.sh

## Reading it

All queries run in Grafana → Explore (Prometheus or Loki). Everything below is
PII-free by construction (OPS-3): route templates and numeric status codes
only, never a path, token or query string.

### What is where

| Data | Source | Job / stream |
|---|---|---|
| host CPU, memory, disk | node-exporter | Prometheus job `node` |
| per-container CPU, memory, restarts | cAdvisor | Prometheus job `cadvisor` |
| Go app: HTTP, UbyPort, jobs, AI, DB pool | `/metrics` on `ubyhost-go:8081` | Prometheus job `ubyhost-go` |
| every container's logs | alloy | Loki, label `container` |

### Host (job `node`)

    # CPU % used, 5 m average
    100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))
    # memory % used
    100 * (1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes)
    # disk % used on /
    100 * (1 - node_filesystem_avail_bytes{mountpoint="/"} / node_filesystem_size_bytes{mountpoint="/"})

### Containers (job `cadvisor`)

    # CPU cores per container
    sum by (name) (rate(container_cpu_usage_seconds_total{name!=""}[5m]))
    # memory per container
    sum by (name) (container_memory_usage_bytes{name!=""})
    # restarts in the last hour
    sum by (name) (increase(container_start_time_seconds{name!=""}[1h]))

### Go app (job `ubyhost-go`)

Metric families: `ubyhost_go_up`, `ubyhost_go_http_requests_total{route,code}`,
`ubyhost_go_http_request_duration_seconds{route,code}` (histogram),
`ubyhost_go_ubyport_calls_total{op,result}` and `ubyhost_go_ubyport_duration_seconds{op}`,
`ubyhost_go_job_runs_total{kind,ok}` and `ubyhost_go_job_duration_seconds{kind}`,
`ubyhost_go_ai_calls_total{feature,ok}` and `ubyhost_go_ai_duration_seconds{feature}`,
`ubyhost_go_db_pool_{acquired,idle,total,max}_conns{pool}` and `ubyhost_go_db_pool_empty_acquire_total{pool}`.
Both slots are scraped; the idle slot is stopped, so `up == 0` for it is normal.

    # a live slot is up
    max(up{job="ubyhost-go"})
    # 5xx rate per route template
    sum by (route) (rate(ubyhost_go_http_requests_total{code=~"5.."}[15m]))

### Logs (Loki)

The live app emits JSON `slog` (`UBYHOST_LOG_FORMAT=json`, default in
`deploy/lightsail/.env.example`). HTTP access lines use `msg="http_request"` with
`method`, `route` (template only — never raw paths or tokens), `status`, `ms`, and
W3C `trace_id`. Slow PostgreSQL queries log as `slow_query` (verb + table only;
never bind args). Filter on the running slot:

    {container=~"ubyhost-ubyhost-go.*"} | json | msg="http_request"

Examples:

    # 5xx by route template, last hour
    sum by (route) (count_over_time({container=~"ubyhost-ubyhost-go.*"} | json | msg="http_request" | status >= 500 [1h]))
    # scheduler alive (jobs run inside ubyhost-go)
    sum(increase(ubyhost_go_job_runs_total[1h])) > 0

### Deliberate gaps (do not "fix" without an owner decision)

- Caddy request metrics are not collected: brief 1808 is a planned win, OPS-3
  keeps caddy access logs off, and `/metrics` stays container-local. Traffic by
  status is measured at the app (`ubyhost_go_http_requests_total`).
- Postgres has no exporter (new dependency, owner decision): per-container
  CPU/RAM comes from cAdvisor; slow queries appear in Loki via `slow_query`
  (200 ms+ threshold in `go/internal/obs/pgx_tracer.go`).
- Per-owner request volume in Loki (`host=` on access lines) was a Python-era
  field; Go access logs do not include `host` yet — use Prometheus route
  counters or admin audit until a PII-safe host id is added to `http_request`.

## Distributed tracing (OpenTelemetry -> Alloy -> Grafana Cloud Tempo)

- **Opt-in.** Set `OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy:4318` and fill `GRAFANA_TEMPO_{URL,USER,TOKEN}` in `deploy/lightsail/.env`. While the endpoint is blank, nothing is exported. Alloy listens on the compose-internal `web` network only; port 4318 is never published on the host.
- **Sampling.** `ubyport.*` and all background `job.*` spans are always sampled. Routine HTTP requests are head-sampled at `OTEL_TRACES_SAMPLER_ARG` (default `0.10`).
- **Privacy boundary.** `NewPIIScrubbingExporter` enforces an attribute allowlist and drops any value containing `@`, `/s/`, `Bearer `, or `token=`. SQL bind args and raw URL paths are never recorded. Grafana Labs is already a listed ROPA subprocessor; set Tempo retention to 7-14 days.
- **Resources.** When you enable OTel, bump `UBYHOST_GO_MEM=256m` and `UBYHOST_GO_MEMLIMIT=200MiB`.
- **Check.** In Grafana, Explore -> Tempo, confirm traces arrive for `service.name="ubyhost-go"`. Click a `trace_id` in Loki to jump to its trace.

## Verifying the pipeline (post-deploy health check)

On the Lightsail host, in `deploy/lightsail/`:

```bash
# Alloy is up and error-free
docker compose --profile monitoring ps
docker logs ubyhost-alloy-1 --since 15m 2>&1 | grep -Ei 'error|401|403' || echo none

# Loki: entries read and forwarded, nothing stalled at relabel
IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' ubyhost-alloy-1)
curl -s http://$IP:12345/metrics | grep -E '^loki_(source_docker|relabel|write)'
# loki_source_docker_target_entries_total climbing,
# loki_relabel_entries_written climbing (0 here = entries rejected downstream),
# loki_write_dropped_entries_total absent or 0.
```

Then in Grafana, Explore → Loki: `{container=~".+"}` (last 15m) must show
lines, and Explore → Prometheus: `up` must be 1 for `job="node"`,
`job="cadvisor"` and at least one target of `job="ubyhost-go"`.

Gotcha: Grafana Cloud Loki rejects any push containing an entry older than
its 7-day ingestion window, discarding the whole batch. The config drops
entries older than 168h (`loki.process "drop_old"`), so a long-lived host's
old container logs cannot poison the batches. If logs still fail to arrive,
check `GRAFANA_LOKI_TOKEN` with a one-line smoke push:

```bash
set -a; source ./.env; set +a
curl -sS -u "$GRAFANA_LOKI_USER:$GRAFANA_LOKI_TOKEN" \
  -H 'Content-Type: application/json' -X POST "$GRAFANA_LOKI_URL" \
  --data '{"streams":[{"stream":{"container":"smoke-test"},"values":[["'"$(python3 -c 'import time; print(int(time.time()*1e9))')"'","hello"]]}' \
  -w '\n--- HTTP %{http_code} ---\n'
```

204 = credentials and URL good; 401 = bad token (needs logs:write scope);
400 = read the error body — a `too old` timestamp means the 7-day window.

## Costs and limits

Grafana Cloud free tier (check the current numbers on the pricing page):
roughly 10 000 active Prometheus series and 50 GB log ingestion per month.
This stack uses about 800–1 500 series at a 30 s interval — inside the free
tier, $0, and no AWS credits are touched.
