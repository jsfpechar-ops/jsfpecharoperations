# PR #1463 Round 3 slice 4 (T04 + T05): executor report

Status: review (steps 1 to 7 done; the three new PG tests are unverified because no Postgres is available here)

Done: steps 1 to 7 and the handler test. Decisions from the owner applied: stale push failure releases the row to pending without demoting the map; stale push success marks the row synced and gates only the promotion; a stale probe is a no-op. See the addendum below.

## Addendum: steps 3 to 7

- `channels.go`: the reconnect path no longer writes `verifying` before the token. `ReconnectApartmentAfterToken` runs after the token succeeds.
- `provision.go`: `ReconnectApartmentAfterToken` replaces `ReconnectApartment` and bumps `reconnect_gen`.
- `ari_worker.go`: the probe passes `pm.ReconnectGen` to `MarkPropertyMapActiveGen` and `MarkPropertyMapErrorGen`. A stale 403 does not raise the reconnect exception. `requeue` calls `ReleaseStale` first.
- `pg_adapters.go`: `MarkPushing` stores `claimed_reconnect_gen`. `MarkSynced` promotes only when `o.claimed_reconnect_gen = pm.reconnect_gen`. New `ReleaseStale`. `MarkPropertyMapActive` removed (no callers left).
- Tests: `ari_worker_test.go` and `certification_test.go` fakes updated. The deferred-token test is a non-PG handler test in `channels_test.go`. The three PG tests are in `pms_property_map_hold_pg_test.go`.
- Known residual window: a non-stale 401/403 from a push still demotes through the unversioned `MarkPropertyMapError`. A reconnect committed between `ReleaseStale` and that write could be demoted. This is milliseconds wide and is not fenced.

## Files changed

- `migrations_pg/00052_pms_property_map_reconnect_gen.sql` (new): adds `pms_property_map.reconnect_gen BIGINT NOT NULL DEFAULT 0` and `pms_ari_outbox.claimed_reconnect_gen BIGINT NOT NULL DEFAULT 0`, with matching Down.
- `go/internal/schema/testdata/goose_statements_golden.json`: regenerated with `go test ./internal/schema/ -run TestGooseFilesMatchPython -args -update-golden`.
- `go/internal/pms/store.go`: `PropertyMapRecord.ReconnectGen`, `reconnect_gen` in `propertyMapColumns`, `scanPropertyMap`, and `UpsertPropertyMap` (13 params).

## Commits

- `9fafeccfa` 1463 step 1: migration 00052 and golden regen.
- Step 2 commit: see the push line below.

## Commands and results

- `gofmt -l ./internal/pms ./internal/web/pmsweb`: no output (clean).
- `go vet ./internal/pms/... ./internal/web/pmsweb/... ./internal/schema/...`: no output (clean).
- `go test ./internal/pms/... ./internal/web/pmsweb/... ./internal/schema/... -count=1`: ok for `pms`, `pms/channex`, `web/pmsweb`, `schema`. Skip counts were not captured (no `-v -rs`).
- `python3 scripts/context_lint.py`: OK (WARN lines are pre-existing brief overlaps only).
- `python3 scripts/migration_guard.py origin/main`: OK.
- PG tests: NOT run. `UBYHOST_TEST_DATABASE_URL` was not checked.

## Deviations

1. Base: the brief names `f5ed77af0`. I worked on `ed5a33350` as the request said. Line anchors were close: `ReconnectApartment` is at `provision.go:152`.
2. Migration 00052 holds both columns (the step 7 outbox column too) in one file, as the brief's final form shows.
3. `expected_schema.json` was NOT changed. It has no `pms_property_map` or `pms_ari_outbox` entries (0 matches). Its generator, `App/scripts/pg_schema_golden.py`, is not in this checkout (no `App/` dir). Its `expected_version` is 45, and that was never bumped for 00046 to 00051 either. The schema tests pass unchanged.
4. `UpsertPropertyMap` uses `reconnect_gen = GREATEST(pms_property_map.reconnect_gen, EXCLUDED.reconnect_gen)` on conflict. The brief did not specify this. It keeps the counter monotonic.

## Questions

1. Brief step 7 gates the outbox row state itself: `MarkSynced` with `claimed_reconnect_gen IN (SELECT ...)`. A stale push would then leave rows in `pushing` until the lease expires, not `synced` or `failed`. Should stale rows be released to `pending`, or only the map promotion be gated? The `IN (SELECT ...)` should probably be a scalar `=` subquery. Owner or lead to decide before step 7.
2. Ownership of the `expected_schema.json` regeneration (see deviation 3).

## Remaining work (for the next session)

- Step 3: `go/internal/web/pmsweb/channels.go` (about lines 155 to 215). Move `CreateOneTimeToken` before the status write.
- Step 4: `go/internal/pms/provision.go` (lines 142 to 170). Add `ReconnectApartmentAfterToken` with the gen bump. `ReconnectApartment` has one caller, `channels.go:168`.
- Step 5: `go/internal/pms/ari_worker.go` (lines 123 to 157). Capture `pm.ReconnectGen` and pass it through. The worker interface is at lines 36 and 43.
- Step 6: `go/internal/pms/pg_adapters.go`. Add `MarkPropertyMapActiveGen` and `MarkPropertyMapErrorGen` (currently lines 649 to 665). Callers of the old methods remain at `ari_worker.go:145,162,246`, plus `ari_worker_test.go` fakes at lines 43 and 50.
- Step 7: `MarkPushing` (line 114) and `MarkSynced` (line 161) gen fence, pending question 1.
- PG tests in `go/internal/pms/pms_property_map_hold_pg_test.go`, and update `ari_worker_test.go`.

Push: `origin HEAD:cursor/ubyhost-ultra-autopilot`. PR #1463 stays Draft. No new PR was opened.
