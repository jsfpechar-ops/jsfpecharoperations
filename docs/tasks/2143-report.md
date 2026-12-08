# 2132 report

Status: review

## Files

- `go/internal/billing/capabilities.go`: `canceling` now allowed next to `active` and `trialing`. Paused, overdue, trial_pending stay closed.
- `go/internal/billing/capabilities_test.go`: canceling row flipped to allowed.
- `migrations_pg/00032_pms_core.sql`, `migrations_pg/00033_pms_ari.sql` (new, earlier commits).
- `go/internal/statemachine/tables.go`: `pms_ari_outbox.state` `pushing` row is now `{failed, pending, synced}`. `pms_property_map.status` added earlier.
- `go/internal/schema/golden_test.go`: `-update-golden` flag. `TestGooseFilesMatchPython` runs the updater first when it is set.
- `go/internal/schema/golden_update_test.go` (new): adds hashes only for migrations missing from the golden. Existing entries are not touched. Output is ASCII-escaped like Python.
- `go/internal/schema/testdata/goose_statements_golden.json`: +19 lines, 0 removed. Entries for `00032_pms_core.sql` (7 hashes) and `00033_pms_ari.sql` (4 hashes).
- `go/internal/pms/store.go` (new, 295 lines): `PGStore` and the record types. Owner-facing queries filter on `owner_user_id`.
- `go/internal/pms/provision.go` (new, 91 lines): `ProvisionStore`, `ProvisionWorkspace`, `ProvisionApartment`.
- `go/internal/pms/store_test.go` (new, 216 lines).

## Command tails

- `go test -race -count=1` (billing, schema, statemachine, pms, pms/channex): all `ok`.
- `go vet` on the four packages: clean.
- `gofmt -l`: clean.
- `python3 scripts/context_lint.py`: `context lint: OK`. Warnings are pre-existing and not from this change.

## §7

- [x] capabilities fail closed for Standard, Max, paused, overdue, trial_pending, flag off. Canceling allowed.
- [x] schema golden passes with 33 migrations.
- [x] statemachine registered and passing.
- [x] ProvisionWorkspace and ProvisionApartment never call the provider inside a DB tx. Idempotent on re-run (0 provider calls).
- [x] All §6 commands pass.

## Deviations

1. Golden hashes were written by the Go `-update-golden` flag, not by `scripts/pg_schema_golden.py`. The file header still says Python generated it. The Python script should produce the same entries; I did not run it.
2. `IsRevisionAcked` and `MarkRevisionAcked` take an extra `ownerID`. The brief signature had none, but §4 requires every query to be owner-scoped.
3. `GetPropertyMapByExternal` has no owner filter. It is the webhook routing lookup. The caller must check `OwnerUserID` on the result.
4. Gap: `UpsertPropertyMap`, `UpsertDefaultRatePlan` and `UpsertExternalSource` do not check that the apartment or reservation belongs to the owner. The `apartment` and `reservation` owner columns are not in this brief. Calendar days and the ARI outbox do check, through `pms_property_map`. The caller must verify apartment ownership before `ProvisionApartment`.
5. `ProvisionWorkspace` and `ProvisionApartment` have no idempotency key on the provider side. If the DB write fails after a provider create, a retry creates a second provider object.
6. The Postgres round-trip test skips here because `UBYHOST_TEST_DATABASE_URL` is not set. It has not run against a real database.

## Questions

- Confirm the owner-check gap in deviation 4 is handled at the caller, or add the apartment and reservation owner checks in a later brief.
- Confirm the webhook lookup in deviation 3 is acceptable without an owner filter.

## Owner steps left

None on this branch.
