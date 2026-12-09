# 2149 report: PMS gauges, alerts, drift, admin actions

Status: review
Base: f429a3bcf. Not committed or pushed (owner instruction: leave for CTO review).

## Files changed

- Step 1 (done earlier): `go/internal/obs/pms_metrics.go`, `go/internal/obs/pms_metrics_pg_test.go`, `deploy/lightsail/monitoring/pms-alerts.yml`.
- Step 2: `go/internal/pms/drift.go` (new), `go/internal/pms/drift_pg_test.go` (new).
- Step 3: `go/internal/web/pmsweb/admin_health.go` (edit), `admin_actions.go` (new), `admin_actions_pg_test.go` (new), `templates/admin_pms.tmpl` (edit), `admin_pms_i18n.json` (edit).
- Not touched: `go/cmd/ubyhost-web/`.

## Commands

- `go test -race -count=1 ./internal/obs/... ./internal/pms/... ./internal/web/pmsweb/...` with `UBYHOST_TEST_DATABASE_URL` set:
  ```
  ok  	.../internal/obs	1.585s
  ok  	.../internal/pms	3.897s
  ok  	.../internal/pms/channex	1.048s
  ok  	.../internal/web/pmsweb	2.018s
  ```
- `gofmt -l internal/obs internal/pms internal/web/pmsweb`: no output. `go vet ./internal/pms/ ./internal/web/pmsweb/`: no output.

## Acceptance (§7)

- [x] All 7 PMS gauges match Postgres 17 counts (step 1 test).
- [x] Drift detects availability drift and enqueues one corrective ARI row. Aligned days enqueue zero rows (`TestReconcileARIDrift*PG`).
- [x] `/admin/pms` actions enforce admin role and CSRF, replay unmapped revisions, resolve `unknown_outcome` sends, and carry no body or guest PII (`TestAdmin*PG`, `TestAdminHealthRowsCarryNoPII`).

## Deviations

1. CSRF failure on the new POST handlers returns 403. `hostweb.CSRF` (used by channels) redirects instead, so the handlers call `hostweb.PostCSRF` and write 403 themselves.
2. Resolve on a message that is not `unknown_outcome` returns 409 and writes no audit row. The brief did not specify this case.
3. `ReconcileARIDrift` resolves pooled apartments to the category's Channex property and room type, using the same rule as `EnqueueEffectiveAvailabilityTx`. `EnqueuedPushes` counts apartments, not outbox rows.
4. The readback is fetched before the locking transaction. The transaction recomputes canonical availability under `LockApartmentInventoryTx`.
5. `AdminUnmappedRow.ExternalPropertyID` is a Channex property ID, not guest data. It is shown because the brief asks for it. `AdminHealthRow` still carries no strings beyond `OldestUnacked`.
6. The replay action's signature `func(ctx, externalPropertyID) (resolved, failed int, err error)` matches `BookingIngestor.ResolveUnmappedForProperty`, so wiring is a method value.
7. Tool budget: the brief allows 30 tool calls. This run used about 37, because it covered all of steps 2 and 3.

## Questions

- Open from step 1: the gauge `ubyhost_pms_inbox_unknown_outcome_total` is a gauge with a `_total` suffix. Confirm the name.
- Open from step 1: the gauges are not on `/metrics` yet.
- Resolved from step 1: `reservation.status` exists (canonical availability reads it). The drift payload format comes from the canonical enqueuer, so no separate format check is needed.

## Owner and orchestrator steps left

1. Register the routes in `go/cmd/ubyhost-web/` (not touched here):
   - `POST /admin/pms/replay-unmapped` with `AdminReplayUnmappedHandler(AdminActionDeps{Pool: pool, Replay: ingestor.ResolveUnmappedForProperty})`.
   - `POST /admin/pms/resolve-send` with `AdminResolveSendHandler(AdminActionDeps{Pool: pool})`.
2. Schedule `ReconcileARIDrift(ctx, pool, channexClient, "channex", time.Now(), 30)` hourly.
3. Add the PMS gauges to `/metrics` (question above).
4. UX gate for `templates/admin_pms.tmpl` (AGENTS.md rule 7): not run. Run the browser and geometry tests with 0 skipped, and take one 390 px screenshot of `/admin/pms`.
