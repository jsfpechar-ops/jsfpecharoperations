# PR #1463 Round 3 slice 3 (T03): pooled inventory enqueue report

Status: review (PG tests unverified, see below)

## Changes

- `go/internal/pms/inventory.go`: `EnqueueEffectiveAvailabilityTx` enqueues on the canonical mapped apartment via new helper `resolveCanonicalMapApartmentTx`.
- `go/internal/pms/pricing.go`: restriction enqueue in `PropagateDerivedRatePlansTx` uses the same helper. The apartment there always has its own map row, so the substitution is the identity today. Kept per brief.
- `go/internal/pms/pg_adapters.go`: `Pending` admits a row only when its apartment has an eligible map (`EXISTS ... status IN ('active','verifying')`). New `RelocateOrphanedOutboxRows` moves stranded pending rows onto the canonical pooled sibling.
- `go/cmd/ubyhost-web/register_pms.go`: calls `RelocateOrphanedOutboxRows` at the start of the PMS worker closure, logging the moved count.
- `go/internal/pms/pms_property_map_hold_pg_test.go`: adds `TestPendingAndClaimFollowCanonicalPooledMapPG` and `TestRelocateOrphanedOutboxRowsPG`, plus seed helper `seedPooledSiblingsPG`.

The enqueue address change does NOT alter Channex payloads. The payload is still keyed by the pooled external property and room-type IDs. Only `pms_ari_outbox.apartment_id` changes to the canonical sibling.

No schema change, no new migration file, no new dependency.

## Deviations

- Brief named `ariWorker.Start(...)` in `register_pms.go`. No such call exists. The ARI worker is driven by the ticker closure returned from `pmsWorkerTask`. The relocation call is the first statement of that closure.
- The brief's relocation SQL joins `pms_property_map` without a provider filter. Kept as written. Only the `channex` provider exists today.

## Test results

- `gofmt -l ./internal/pms ./internal/web/stays ./cmd/ubyhost-web`: clean.
- `go vet ./internal/pms/... ./internal/web/stays/... ./cmd/ubyhost-web/...`: exit 0.
- `go test ./internal/pms/... ./internal/web/stays/... ./cmd/ubyhost-web/... -count=1 -v`: all packages `ok`, 0 FAIL. Aggregate `--- PASS` lines 367, `--- SKIP` lines 87 (all DB-backed, `UBYHOST_TEST_DATABASE_URL` unset).
- `python3 scripts/context_lint.py`: OK.
- `python3 scripts/migration_guard.py origin/main`: OK.

## Unverified

- The two new PG tests and the existing Pending/MarkPushing PG tests were SKIPPED. No PostgreSQL in the executor VM, so the SQL in `Pending`, `RelocateOrphanedOutboxRows`, and the enqueue path has not run against a database. CI or an owner run with `UBYHOST_TEST_DATABASE_URL` is required before merge.
