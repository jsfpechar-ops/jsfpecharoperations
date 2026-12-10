# PR #1463 Slice 4 (F05, F12, F13) report

Status: Slice 4B (F05) complete and verified. F12 not started; next turn. Slice 4 stays open until F12 lands.

## Head

- Head in: `1dc6360b0` (Slice 4 step 1, F13 update-path overlap probe).
- Head out: this commit on top of `1dc6360b0`.

## F13 (done in step 1)

- `go/internal/pms/pg_adapters.go` `UpsertFromRevision` update branch: probe `findLegacyICalOverlapsTx` when the dates move and the stay stays assigned. Adds `pms_ical_overlap` in the same transaction.
- `go/internal/pms/ical_update_overlap_pg_test.go` (new): `TestUpsertDateMoveRaisesIcalOverlapPG`. Needs PG, skipped here.

## F05 (this turn)

- Migration `migrations_pg/00047_pms_property_map_verifying.sql` (new): replaces `pms_property_map_status_check` to allow `verifying`. Down path maps `verifying` back to `error`.
- `go/internal/schema/testdata/goose_statements_golden.json`: regenerated with `go test ./internal/schema/... -update-golden`. This is the only golden that changed.
- `go/internal/statemachine/tables.go` `pms_property_map.status`: `error` → `verifying`; `verifying` → `active`, `error`, `paused`. Reformatted with `gofmt -w`.
- `go/internal/pms/channex/health.go`: `ConnectionVerifying = "verifying"`. `NeedsReconnect` is true for `error` and `verifying`.
- `go/internal/pms/pg_adapters.go`:
  - `Pending`: a `NOT EXISTS` clause skips outbox rows for a property map whose status is not in (`active`, `verifying`). Apartments with no map row keep today's behaviour.
  - `MarkPropertyMapError`: source states include `verifying`, so a 401/403 during verification drops the map back to `error`.
  - `MarkSynced`: after a successful push, promotes `verifying` maps to `active` when a synced outbox row belongs to them.
- `go/internal/pms/ari_worker.go` `requeue` (ErrForbidden): marks the map `error` first, then `Retry`s each row with its attempt count and `available_at = now`, so payloads stay intact and nothing is failed. Then raises `pms_channel_reconnect`. Rows are no longer marked `failed`.
- `go/internal/web/pmsweb/channels.go` reconnect: sets `verifying` instead of `active`. The notice is `channels.notice.verifying` while verifying. The `connected` notice still shows when chat is ready and the map is not verifying.
- `go/internal/web/pmsweb/i18n.json`: `channels.notice.verifying` added (cs and en).
- Tests:
  - `go/internal/pms/ari_worker_test.go` `TestARIForbiddenRequeuesRowsWithoutFailing` (runs here): after a 403, the row is `pending` (not failed) and `pms_channel_reconnect` is raised.
  - `go/internal/pms/pms_property_map_hold_pg_test.go` (new) `TestPendingSkipsHeldPropertyMapPG`: a held (`error`) map's row is not claimed; an active map's row is. Needs PG, skipped here.

## Commands (after the F05 edits)

- `gofmt -l .`: empty output.
- `go vet ./internal/pms/... ./internal/web/pmsweb/...`: empty output.
- `go test ./internal/pms/... ./internal/web/pmsweb/... ./internal/schema/... ./cmd/ubyhost-web/... -count=1`:
  - `ok  internal/pms`
  - `ok  internal/pms/channex`
  - `ok  internal/web/pmsweb`
  - `ok  internal/schema`
  - `ok  cmd/ubyhost-web`
  - PG-backed tests skip without `UBYHOST_TEST_DATABASE_URL`. The new PG tests (`TestUpsertDateMoveRaisesIcalOverlapPG`, `TestPendingSkipsHeldPropertyMapPG`) and the existing PG tests have NOT run here. Pass/skip counts are not captured because the output was tailed.
- `python3 scripts/migration_guard.py origin/main`: `migration guard: OK`.

## Residual risks

- `Drain` may loop after a 403 until `Pending` stops claiming. That relies on the PG gate; the unit test covers only `pushBatch` and `requeue`.
- Hold is not one transaction: `MarkPropertyMapError` runs before the row `Retry` calls and the exception. A crash between them leaves the map at `error` with rows still `pushing` until the lease expires. Lease reclaim then returns them to `pending`, and the gate holds them.
- A verifying map's first batch is the probe. If Channex still refuses the credentials, the batch goes back to `error`. That is the intended recovery.
- Chat freshness (F12) will use `last_sync_at`, not message timestamps.

## Remaining (F12, next turn)

- `channels_hub.go` pill logic from `last_*` evidence, with 24 h bookings and chat windows and 12 h prices window. Pending shows waiting; paused shows paused; error or verifying shows reconnect.
- i18n keys (cs and en): `channels.pill.stale`, `channels.pill.reconnect`, `channels.pill.paused`.
- `channels.go` `baseData` evidence query and the `channelsPills` signature change.
- Tests for the pill states.

## Questions for the orchestrator

1. Are PG-backed tests run in CI? Locally they skip, so the two new PG tests are unverified until a DB run.
