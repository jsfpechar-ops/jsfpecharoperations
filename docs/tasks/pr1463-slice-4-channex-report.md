# PR #1463 Slice 4 (F05, F12, F13) report

Status: review. All three findings are implemented and verified with the non-PG tests. Live PG-backed tests run in CI and the final verification pass.

## Head

- Slice 4 start: `97494c0b4`.
- Step 1 (F13 update-path overlap probe): `1dc6360b0`.
- Slice 4B (F05): `7e1d00350`.
- Slice 4C (F12, this commit): on top of `7e1d00350`.

## F13: iCal overlap on date-moving Channex updates

- `go/internal/pms/pg_adapters.go` `UpsertFromRevision` update branch: when the dates move and the stay stays assigned, probe `findLegacyICalOverlapsTx` on the resulting unit and add `pms_ical_overlap` in the same transaction.
- `go/internal/pms/ical_update_overlap_pg_test.go` (new): `TestUpsertDateMoveRaisesIcalOverlapPG`. PG-backed.
- Not done: half-open edge tests and the pooled multi-unit case, and the `needs_resolution` hint. Both were dropped from scope.

## F05: recoverable hold and verifying reconnect

- Migration `migrations_pg/00047_pms_property_map_verifying.sql` (new): CHECK allows `verifying`. Down maps `verifying` back to `error`.
- `go/internal/schema/testdata/goose_statements_golden.json`: regenerated with `-update-golden`.
- `go/internal/statemachine/tables.go`: `error` → `verifying`; `verifying` → `active`, `error`, `paused`.
- `go/internal/pms/channex/health.go`: `ConnectionVerifying`. `NeedsReconnect` covers `error` and `verifying`.
- `go/internal/pms/pg_adapters.go`:
  - `Pending` skips rows whose property map is not `active` or `verifying`.
  - `MarkPropertyMapError` also accepts `verifying`.
  - `MarkSynced` promotes `verifying` maps to `active` on a successful push.
- `go/internal/pms/ari_worker.go` `requeue` (403): marks the map `error`, then `Retry`s the rows (payloads intact, not failed), then raises `pms_channel_reconnect`.
- `go/internal/web/pmsweb/channels.go` reconnect: sets `verifying` instead of `active`.
- Tests: `TestARIForbiddenRequeuesRowsWithoutFailing` (non-PG, passes). `TestPendingSkipsHeldPropertyMapPG` (new, PG-backed).

## F12: evidence-based Live Sync Health pills

Pill evidence:
- **bookings**: newest `reservation.updated_at` where `source='channex'`. Window 24 h.
- **prices (ARI)**: newest `pms_ari_outbox.processed_at` where `state='synced'`. Window 12 h.
- **chat**: `pms_property_map.last_sync_at`. Window 24 h. Chat counts as working only when the chat channel is enabled.

Pill states (mapping from property-map status plus evidence):
- `error` → `reconnect`.
- `verifying` → `verifying`.
- `paused` → `paused`.
- `active` with a stamp inside the window → `ok`.
- `active` with a stamp older than the window → `stale`.
- `active` with no stamp → `waiting`.
- `pending` (no first sync yet) → `waiting`.

Aggregate:
- The hub row and the apartment page status take the worst of bookings, prices and chat. Rank: ok < paused < waiting < stale < verifying < reconnect.
- Worst `reconnect` or `verifying` → `channels.status.reconnect` (needs setup).
- Worst `stale` → `channels.status.stale` (not needs setup).
- All `ok` → `channels.status.connected`.
- Anything else → `channels.status.messages_pending` (needs setup).

Code:
- `go/internal/web/pmsweb/channels_hub.go`:
  - `channelsHubSQL` also returns the three evidence stamps.
  - `channelsStampsSQL` plus `fillChannelsStamps` load the same stamps for one apartment.
  - `channelsPillState`, `channelsPillStates`, `channelsRowAggregate`, `channelsPills(mapped, ev, now)`, `parseEvidenceStamp`.
  - Window constants: `channelsBookingsWindow`, `channelsPricesWindow`, `channelsChatWindow`.
- `go/internal/web/pmsweb/channels.go` `baseData`: fills evidence and uses the aggregate for status and steps. The `channelsPills` call takes `ev` and `time.Now()`.
- Review pill: kept as before (on when chat is enabled and healthy). No Review Autopilot pill.
- Template: unchanged. Pill labels are keys only.

i18n (cs and en, `go/internal/web/pmsweb/i18n.json`):
- `channels.pill.stale`, `channels.pill.reconnect`, `channels.pill.verifying`, `channels.pill.paused`.
- `channels.hub.sync_stale`, `channels.status.stale`.
- `channels.notice.verifying` (from 4B).
- The existing `channels.pill.prices` label is kept for the ARI pill. The orchestrator's name `ari` is the same pill.

Tests:
- `go/internal/web/pmsweb/channels_pills_test.go` (new):
  - `TestChannelsPillStateWindows`: paused, pending, active without evidence, fresh, stale, the 12 h ARI window, error, verifying.
  - `TestChannelsRowAggregateWorstPillWins`: connected, stale, verifying, error, no evidence, chat disabled.
  - `TestChannelsPillsChatAndReviews`: four pills, chat state from evidence, chat disabled shows waiting, unmapped shows off.
  - `TestParseEvidenceStamp`.
- Existing `TestChannelsI18nParityAndCopy` and `TestChannelsTemplateNoInlineStyleAndKeysExist` pass with the new keys.

## Commands (after Slice 4C)

- `gofmt -l .`: empty output.
- `go vet ./internal/web/pmsweb/...`: empty output.
- `go test ./internal/web/pmsweb/... ./cmd/ubyhost-web/... -count=1`:
  - `ok  internal/web/pmsweb`
  - `ok  cmd/ubyhost-web`
  - All 4 new channel tests and the existing channel tests pass. The `-run` filter output shows each as PASS.
- `python3 scripts/context_lint.py`: `context lint: OK`. The WARN lines are pre-existing brief-ownership notices.
- Also run earlier in this slice (4B, unchanged): `go test ./internal/pms/... ./internal/schema/...` ok; `migration_guard.py origin/main` OK.

## Residual risks

- The hub and apartment SQL that reads reservation, outbox, and property-map stamps is not run by the non-PG tests. The first real run is in CI. Column types are assumed (text or timestamptz). `parseEvidenceStamp` accepts both forms, but a wrong column name would surface only in CI.
- Chat freshness uses `pms_property_map.last_sync_at`, not message timestamps. Chat can read `ok` from a map sync even when no guest messages moved.
- The bookings window counts `reservation.updated_at`, which also moves on host edits, not only Channex inbound. A host edit can make bookings look fresh.
- `Drain` may loop after a 403 until `Pending` stops claiming. That relies on the PG gate. Covered only by the PG test.
- The 403 path is not one transaction (see 4B notes).
- The hub row status is now evidence-based. An apartment with no bookings in 24 h shows `messages_pending` ("waiting"), not `connected`. This is intentional but a visible change.

## Questions for the orchestrator

1. Confirm the paused state shows `channels.pill.paused` rather than `waiting`. The brief listed only waiting, stale, reconnect, and verifying.
2. Confirm that a booking edit by the host should not count as booking evidence. Currently `reservation.updated_at` counts. Tightening it would need a Channex-specific stamp.
