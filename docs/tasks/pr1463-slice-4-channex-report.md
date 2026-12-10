# PR #1463 Slice 4 (F05, F12, F13) report

Status: blocked (executor checkpoint). Partial: F13 done. F05 and F12 not started. Continue in a fresh session.

## Head

- Head in: `32a157996` (the blocked-report commit on top of `97494c0b4`).
- Head out: this commit on top of `32a157996`.

## Done: steps 1 to 1 (F13 update-path overlap probe)

- `go/internal/pms/pg_adapters.go` `UpsertFromRevision` update branch (`case !filedConflict`): added a `dateMoved` check (`prevFrom`/`prevTo` vs `rev.ArrivalDate`/`rev.DepartureDate`). When the stay is not a cancel, the dates moved, and `nextAssignState == "assigned"`, it runs `findLegacyICalOverlapsTx` on `nextAptID` and appends the same `pms_ical_overlap` exception draft the insert path uses. The probe sits just before the `UPDATE reservation` statement, so the exception is written in the same transaction as the update.
- `go/internal/pms/ical_update_overlap_pg_test.go` (new file, not in the brief's list): `TestUpsertDateMoveRaisesIcalOverlapPG`. It inserts a non-overlapping Channex booking, asserts zero `pms_ical_overlap` exceptions, moves the dates to overlap an active iCal stay, and asserts one exception. It needs PG and is skipped here.
- Insert path is unchanged. Half-open edge tests and pool multi-unit tests are not added yet.
- Residual: the update probe does not write a host-resolution hint (`needs_resolution`). The orchestrator did not request it and it would need a schema column.

## Commands (after the F13 edit)

- `gofmt -l .`: empty output.
- `go vet ./internal/pms/...`: empty output.
- `go test ./internal/pms/... -count=1`:
  - `ok  github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms 0.026s`
  - `ok  github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex 0.021s`
  - PG tests skip without `UBYHOST_TEST_DATABASE_URL`, so the new PG test has not run.
- `python3 scripts/migration_guard.py origin/main`: `migration guard: OK`.
- Not run this session: `go vet ./internal/web/pmsweb/...`, `go test ./internal/web/pmsweb/... ./internal/schema/... ./cmd/ubyhost-web/...`.

## Left (from the orchestrator brief)

1. F05 property-map hold:
   - `pg_adapters.go` `Pending`: skip rows where the map is not in `active` or `verifying`. Use `NOT EXISTS (... status NOT IN ('active','verifying'))` so apartments without a map keep today's behaviour.
   - `pg_adapters.go` `MarkPropertyMapError`: include `verifying` in its source states.
   - `pg_adapters.go` `MarkSynced`: after a successful push, promote `verifying` maps to `active`.
   - `ari_worker.go` `requeue` (ErrForbidden): mark the map first, then `Retry` the rows (keep payloads, `available_at = now`) instead of `Fail`, then raise the exception.
   - New migration `migrations_pg/00047_pms_property_map_verifying.sql` to replace the CHECK constraint with `('pending','active','paused','error','verifying')`. The schema golden has no CHECK text, so no golden update is expected.
   - `go/internal/statemachine/tables.go` `pms_property_map.status`: add `verifying`; `error` → `verifying`; `verifying` → `active`, `error`, `paused`. Run `gofmt -w` after editing the map literal.
   - `go/internal/pms/channex/health.go`: add `ConnectionVerifying = "verifying"`; `NeedsReconnect` covers error and verifying.
   - `go/internal/web/pmsweb/channels.go` reconnect (about line 209): set `verifying` instead of `active`; use a new notice key for the verifying state.
   - Design deviation to confirm: the orchestrator said not to claim verifying rows. That would make verification impossible, so verifying rows must be claimed. The first successful push is the probe.
   - Test: a 403 leaves rows pending and not failed; a second batch after the 403 does not claim them. Use PG where possible.
2. F12 pills:
   - `channels_hub.go`: replace `channelsPills` with an evidence-based version. Inputs are the property-map status plus `last_*` stamps. Bookings and chat use a 24 h window; prices use 12 h. Pending maps show waiting; paused shows paused; error or verifying shows reconnect; active with no evidence shows waiting; stale when older than the window.
   - Evidence: bookings from `reservation.updated_at` where `source='channex'`; prices from `pms_ari_outbox.processed_at` where `state='synced'`; chat from `pms_property_map.last_sync_at`. The chat source is a limitation: there is no message timestamp to use.
   - `channels.go` `baseData` (line 92 call site) needs the evidence query and a `now`.
   - i18n keys (cs and en) for `channels.pill.stale`, `channels.pill.reconnect`, `channels.pill.paused`, and `channels.notice.verifying`.
   - Tests: `channelsPillState` table test (paused, pending, active without evidence, fresh, stale, 12 h prices window, error, verifying).
   - Reviews pill: keep existing behaviour. Review Autopilot is not used.
3. Screenshots and browser test: not required, because the change only swaps pill label keys. Confirm with the orchestrator before skipping. AGENTS hard rule 7 may require the browser test.

## Questions for the orchestrator

1. Confirm the verifying-claim deviation in F05 (verifying rows are claimed so the first push can verify the reconnect).
2. Confirm that chat freshness may use `pms_property_map.last_sync_at` as the evidence.
3. Confirm whether browser and screenshot evidence is needed for the pill-label-only change.
