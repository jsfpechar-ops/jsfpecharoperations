# 2132 report

Status: blocked
Done: steps 1, 2, 3, 5 (brief §4 numbering). Left: steps 4, 6, 7.

## Files

- `go/internal/billing/capabilities.go` (new): `ResolveCapabilities`, `PMSEnabled`. Step 1.
- `go/internal/billing/capabilities_test.go` (new). Step 1.
- `migrations_pg/00032_pms_core.sql` (new, 4 tables, 7 statements). Step 2.
- `migrations_pg/00033_pms_ari.sql` (new, 3 tables, 4 statements). Step 3.
- `go/internal/statemachine/tables.go`: added `pms_ari_outbox.state`, `pms_property_map.status`. Step 5.
- `go/internal/statemachine/tables_test.go`: machine count 12 to 14 (not in brief §3). Step 5.

## Command tails

- `go test -race ./internal/billing/...`: `ok .../billing 1.097s`. gofmt clean.
- `go test -race ./internal/statemachine/...`: `ok .../statemachine 1.008s`. gofmt clean.
- `go test ./internal/schema/...`: `--- FAIL: TestGooseFilesMatchPython` / `golden has 31 goose files, migrations_pg has 33`.
- Not run: `go vet`, `context_lint.py`, pms tests (no pms files yet).

## §7

- [x] capabilities fail closed (paused, canceling, overdue, flag off)
- [ ] schema golden passes (step 4 blocked)
- [x] statemachine registered and passing
- [ ] ProvisionWorkspace / ProvisionApartment (not written)
- [ ] all §6 commands pass

## Deviations

1. Step 4 blocked. The edit and read hooks refuse `goose_statements_golden.json` (690 lines), for range reads and edits alike. I did not bypass the hook. Hashes were computed with `UpStatements` and SHA-256 (temporary test file, removed): 7 for `00032_pms_core.sql`, 4 for `00033_pms_ari.sql`. Insert both entries after the `00031_agentic_spine.sql` block (line 416). Until then the schema test fails.
2. Steps 6 and 7 not started (`store.go`, `provision.go`, `store_test.go`). Stopped at the executor tool-call checkpoint.
3. Transitions in `tables.go` are not in the brief. Chosen: outbox `pending` to `pushing`, `pushing` to `synced` or `failed`, `failed` to `pending`. Property map: `pending` or `error` to `active`, `active` and `paused` to `error` or `paused`.
4. FIFO index: §3 says `(owner_user_id, property_id, ...)`, §4 says `(apartment_id, state, available_at, id)`. Used `apartment_id`; there is no `property_id` column.
5. Capabilities allow only `active` and `trialing`. `canceling` fails closed. Confirm.
6. Status is `blocked`, not `review`.

## Questions

- Confirm the transitions in deviation 3 and the `canceling` rule in deviation 5.

## Owner steps left

None. The next session completes steps 4, 6 and 7 on this branch.
