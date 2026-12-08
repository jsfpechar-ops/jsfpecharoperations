# 2140: `pms doctor` CLI, Retention Steps, ROPA/DPA Docs & `/admin` PMS Health Panel

Status: review
Depends on: 2138, 2139 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Harden operations, privacy compliance, and certification readiness for production go-live:
1. **`ubyhost-web pms doctor` CLI subcommand (`go/internal/pms/doctor.go`):** Per Channex's official verification pattern, verifies API key configured → Channex reachable → every active apartment mapped → sampled live readback (`GET /availability` & `GET /restrictions?filter[restrictions]=rate`) matches `property_calendar_day` → `booking_revisions/feed` reachable + pending count → `pms_ari_outbox` stale/failed count. Exits non-zero on failure. Also exposes `ubyhost-web pms recover --since <RFC3339>` for manual time-scoped outage recovery.
2. **Retention steps (`go/internal/retention/`):** Add deterministic retention purge for `pms_revision_log` (30 days), `pms_ari_outbox` (`synced`/`failed` > 30 days), and `inbox_message`/`inbox_thread` (life of stay / 180d for closed inquiries) — keeping `TestStepsOrderMatchesPython` and golden retention tests green!
3. **Privacy & Legal docs:** Document Channex.io LTD (EU-hosted AWS/DO EU, Section 21 EU GDPR DPA, one-way PII firewall, post-ACK `***` masking) in `docs/privacy/ROPA.md` and `docs/privacy/RETENTION.md`.
4. **Admin PMS Health view (`GET /admin/pms`):** Admin-only read-only status table showing connected Ultra workspaces, mapped properties, pending/failed `pms_ari_outbox` count, oldest unacked revision age, and active-property billing count check.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: Every new personal-data table needs a retention line (#2), never log PII or API keys (#2, #3), admin-only authorization check (`IsAdmin`, `403`/`404` for non-admin), `docs/design/design-system.md` compliance.

Exact anchors (verify before editing):
- `go/internal/retention/steps.go:558`: `func stepLegalAcceptance(ctx context.Context, r *runner) (int, error)`
- `go/internal/retention/retention.go:181`: `func Run(ctx context.Context, pool *pgxpool.Pool, cfg Config, today, now time.Time, owner *int64) (Summary, error)`
- `docs/privacy/ROPA.md`: end of processing table
- `docs/privacy/RETENTION.md`: end of retention table

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pms/doctor.go` | create | `DoctorReport`, `RunDoctor(ctx, store, provider, now)` checking API health, mappings, sampled live ARI readback (`filter[restrictions]=rate`), feed pending count, and outbox health + `RecoverBookingsSince` CLI wrapper |
| `go/internal/pms/doctor_test.go` | create | Tests for `RunDoctor` pass & drift-detection failure (mismatched availability/rate on readback, stale outbox, unmapped property) + `RecoverBookingsSince` pagination & dedupe |
| `go/internal/retention/steps_pms.go` | create | `PurgePMSData(ctx, pool, today, owner)` purging expired `pms_revision_log` (30d), `pms_ari_outbox` (30d), and closed non-stay `inbox_thread` (180d) — invoked cleanly after core steps without breaking existing golden step order tests |
| `go/internal/retention/steps_pms_test.go` | create | Tests for retention cutoffs, dry-run vs apply, and cascade safety |
| `go/internal/web/pmsweb/admin_health.go` | create | Admin-only `GET /admin/pms` handler + template (`admin_pms.tmpl`) showing workspace/property health, outbox lag, and active-unit billing reconciliation |
| `go/internal/web/pmsweb/admin_health_test.go` | create | Tests: non-admin rejected (`403`/`404`), admin renders health table, zero PII exposed |
| `go/cmd/ubyhost-web/register_pms_ops.go` | create | Mount `GET /admin/pms` and wire `pms doctor` / `pms recover` subcommand entry |
| `docs/privacy/ROPA.md` | edit | Add Channex WhiteLabel API v1 processing entry (EU AWS/DO hosting, Section 21 EU DPA, one-way PII firewall, post-ACK masking) |
| `docs/privacy/RETENTION.md` | edit | Add retention rows for `pms_revision_log`, `pms_ari_outbox`, `inbox_thread`/`inbox_message`, `pms_review` |

## 4. Steps

1. Implement `go/internal/pms/doctor.go` and `doctor_test.go` (must verify live readback drift, not just HTTP 200!).
2. Implement `go/internal/retention/steps_pms.go` and `steps_pms_test.go`, keeping all existing `retention` golden tests green.
3. Implement `go/internal/web/pmsweb/admin_health.go`, `templates/admin_pms.tmpl`, `admin_health_test.go`, and `go/cmd/ubyhost-web/register_pms_ops.go`.
4. Update `docs/privacy/ROPA.md` and `docs/privacy/RETENTION.md`.
5. Run §6 commands and commit each step (`2140 step k`).

## 5. Do not touch

- Existing `retention` golden test expectations (`go/internal/retention/golden_test.go`).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/pms/... ./internal/retention/... ./internal/web/pmsweb/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/pms/... ./internal/retention/... ./internal/web/pmsweb/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `RunDoctor` catches live ARI drift on readback (`filter[restrictions]=rate`), stale outbox rows, and unmapped properties.
- [ ] Retention purges `pms_revision_log` (30d), `pms_ari_outbox` (30d), and closed non-stay inquiries (180d) while keeping existing retention tests green.
- [ ] `GET /admin/pms` rejects non-admin users and displays zero guest PII.
- [ ] `docs/privacy/ROPA.md` and `docs/privacy/RETENTION.md` updated and `context_lint.py` passes.

## 8. Stop and ask

- Any anchor not found or any existing retention golden test breaks.

## 9. Report

Write `docs/tasks/2140-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
