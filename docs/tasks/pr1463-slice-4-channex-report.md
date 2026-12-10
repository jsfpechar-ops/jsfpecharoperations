# PR #1463 Slice 4 (F05, F12, F13) report

Status: blocked. No code change. Brief §8 stop conditions apply.

## Head

- Head in: `97494c0b4` (confirmed; matches the tip of `origin/cursor/ubyhost-ultra-autopilot`).
- Head out: `97494c0b4` plus this report commit.
- The brief's "Target head going in" line says `9659a8c23`. That SHA is older than the branch tip and was not used. The task statement confirmed `97494c0b4`.

## Blockers (brief §8)

1. **§3.4 anchor missing.** `DisableLegacyICalFeeds` and `StaysOverlap` no longer exist. Commit `de74e3b20` (F20, "remove unwired dormant helpers from release") deleted them. `go/internal/pms/ical_guard.go` is now 38 lines and holds only `findLegacyICalOverlapsTx`. Brief §3.4 says to add a package-doc line about `DisableLegacyICalFeeds`, and that line would point at a function that is not there. Restoring the helper would reverse F20, which is outside this slice.
2. **§3.1 table not found.** `channel_mapping` appears nowhere under `go/internal/schema`, `go/internal/pms`, or the migrations. The map state lives in the property map (`UpsertPropertyMap`, `channex.ApplyProviderError`, `ConnectionError`). The brief's `hold` and `verifying` states need a schema change and a new mapping status. That is more than the single column §8 allows, so it needs an orchestrator decision on the target table.
3. **§3.2 pill logic.** `channelsPills` and the aggregate at `channels_hub.go` ~177 exist, but the new evidence queries (`reservation` source `channex` recency, `pms_ari_outbox` recency per kind) and their i18n keys have not been designed. That is a design decision, not a mechanical edit.

Anchors confirmed present: `ari_worker.go` `requeue` (ErrForbidden branch), `pg_adapters.go` `Pending` (~line 74) and the overlap probe (~line 388), `channels.go` reconnect (`CreateOneTimeToken`, ~line 192).

## Commands run (baseline, no code change)

- `cd go && gofmt -l . 2>&1 | tail -30`: empty output.
- `cd go && go vet ./internal/pms/... ./internal/web/pmsweb/... 2>&1 | tail -30`: the last 30 lines were only module and toolchain download messages (`go1.26.0`). I did not confirm the vet exit status, so treat vet as not run to completion.
- `python3 scripts/migration_guard.py origin/main 2>&1 | tail -30`: `migration guard: OK`.
- Not run: `go test` on pms, pmsweb, ubyport, calendar, mail, hostweb, schema, and the browser layout test. Nothing changed, and the blocker prevents a meaningful run.

## Pass/skip totals

- Not applicable. No tests were run for this slice.

## Residual risks

- None introduced, since nothing changed. The F05 ErrForbidden path still lets later `Pending` rows for the same apartment be claimed, so repeated 403 batches remain possible until this slice lands.

## Questions for the orchestrator

1. Confirm that F20 stands, so `DisableLegacyICalFeeds` stays deleted. If yes, drop the §3.4 doc-line step.
2. Name the table and column for the F05 hold. Options: reuse the property-map status with a new `hold` value, or add a column. Confirm which is allowed.
3. Confirm the N values for F12 (brief suggests 24 h for bookings and chat, 12 h for prices) and whether review autopilot evidence has a non-test caller.
