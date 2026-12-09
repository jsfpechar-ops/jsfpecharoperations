# 2149: Prometheus PMS Gauges, Grafana Alerts, Hourly ARI Drift & /admin/pms Actions (Phase M3.2–M3.3)

Status: done
Depends on: 2146 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Expose live PMS Prometheus gauges (`pms_ari_outbox` lag/failed, `pms_webhook_inbox` lag/failed, oldest unacked revision age in seconds for >10 min alerting, open unmapped revisions, and unresolved inbox sends), add Grafana alert rules, build hourly ARI drift reconciliation (`go/internal/pms/drift.go`), and add CSRF-protected admin operator actions on `/admin/pms` to replay `pms_unmapped_revision` and resolve `unknown_outcome` inbox sends.

## 2. Context

`/metrics` is served by `go/cmd/ubyhost-web/main.go`. `go/internal/obs/metrics.go` holds Prometheus writers.
`/admin/pms` (`go/internal/web/pmsweb/admin_health.go`) MUST NEVER display guest names, emails, message bodies, or PII (`TestAdminHealthRowsCarryNoPII`).
`go/internal/pms/doctor.go` already defines `DoctorReadbackProvider` (`GetAvailability`) satisfied by `channex.Client`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/obs/pms_metrics.go` | create | `PMSSnapshot`, `CollectPMSSnapshot(ctx, pool, now)`, and `WritePMSMetrics(b, snap)` Prometheus text writer. |
| `go/internal/obs/pms_metrics_pg_test.go` | create | Real Postgres 17 test verifying every PMS gauge including `ubyhost_pms_oldest_unacked_revision_age_seconds`. |
| `deploy/lightsail/monitoring/pms-alerts.yml` | create | Prometheus/Grafana alert rules (unacked revision age > 600s critical, ARI outbox failed > 0, webhook inbox failed > 0). |
| `go/internal/pms/drift.go` | create | `ReconcileARIDrift` hourly drift checker comparing Channex `GetAvailability` against Postgres effective availability for next 30 days and enqueueing corrective ARI pushes. |
| `go/internal/pms/drift_pg_test.go` | create | Real Postgres 17 test verifying drift detection and corrective outbox enqueueing (and zero enqueue when aligned). |
| `go/internal/web/pmsweb/admin_health.go` | edit | Extend `AdminHealthData` with PII-free `UnmappedGroups` and `UnknownSends` lists. |
| `go/internal/web/pmsweb/admin_actions.go` | create | Admin-only CSRF-protected `POST /admin/pms/replay-unmapped` and `POST /admin/pms/resolve-send` (`sent`/`failed`) handlers. |
| `go/internal/web/pmsweb/templates/admin_pms.tmpl` | edit | Add operator action tables & 1-click replay/resolve forms (tokens only, zero PII, design system compliant). |
| `go/internal/web/pmsweb/admin_pms_i18n.json` | edit | Add CS/EN parity keys (zero em dashes). |
| `go/internal/web/pmsweb/admin_actions_pg_test.go` | create | Real Postgres 17 test verifying admin-only 403 for non-admin, CSRF 403, replay unmapped, and resolve unknown_outcome send. |

## 4. Steps

1. Implement `go/internal/obs/pms_metrics.go`, test against real Postgres 17, and add `deploy/lightsail/monitoring/pms-alerts.yml`.
2. Implement `go/internal/pms/drift.go` and real Postgres 17 drift test.
3. Extend `/admin/pms` with replay-unmapped and resolve-send actions + tests (zero PII!).

## 5. Do not touch

- Do not break `TestAdminHealthRowsCarryNoPII` or leak any guest PII on `/admin/pms` or `/metrics`.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/obs/... ./internal/pms/... ./internal/web/pmsweb/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] All 7 PMS Prometheus gauges match real Postgres 17 counts & oldest unacked revision age in seconds.
- [ ] Hourly drift reconciliation detects availability drift and enqueues corrective ARI pushes.
- [ ] `/admin/pms` operator actions enforce admin role + CSRF, carry zero PII, replay unmapped revisions, and resolve `unknown_outcome` sends.

## 8. Stop and ask

- Any PII field could appear on `/admin/pms`.

## 9. Report

Write `docs/tasks/2149-report.md` and set `Status: review`.
