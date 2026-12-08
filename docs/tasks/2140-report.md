# 2140 report

Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Not pushed (owner instruction).

## Files
- `go/internal/pms/doctor.go` (198 lines), `doctor_test.go` (156): `RunDoctor` checks mappings, booking feed (pending limit 50), sampled live availability and rate readback (`GetRestrictions` with `fields=["rate"]`) against 7 local days, and outbox (failed, or pending or pushing older than 1 h).
- `go/internal/pms/doctor_store.go` (55): PG implementation of `DoctorStore` (not in the brief's file list).
- `go/internal/retention/steps_pms.go` (75), `steps_pms_test.go` (54): `PMSCutoffs`, `PurgePMSData` (one transaction, rolled back on dry run, owner filter optional).
- `go/internal/web/pmsweb/admin_health.go` (193), `admin_health_test.go` (150), `templates/admin_pms.tmpl` (35), `admin_pms_i18n.json` (CS/EN).
- `go/cmd/ubyhost-web/register_pms_ops.go` (72): `GET /admin/pms` and `ubyhost-web pms doctor`.
- `docs/privacy/ROPA.md`, `docs/privacy/RETENTION.md`: new rows, marked LAWYER REVIEW.

## Command tails
- `go test -race -count=1 ./internal/pms/... ./internal/retention/... ./internal/web/pmsweb/... ./cmd/ubyhost-web/...`: all `ok` (pms, pms/channex, retention, pmsweb, cmd/ubyhost-web).
- `go vet` on the same packages: exit 0.
- `gofmt -l` on new files: no output.
- `python3 scripts/context_lint.py`: `context lint: OK`.

## Acceptance (§7)
- [x] RunDoctor catches availability drift, rate drift, unmapped property, stale outbox, unreachable feed (tests).
- [ ] Retention: `PurgePMSData` is not wired into `retention.Run`. The steps list is unchanged, so the golden and order tests stay green. The DB dry-run and apply test skips without `UBYHOST_TEST_DATABASE_URL`, so it has not run.
- [x] `/admin/pms`: non-admin gets 403 (test), zero PII (reflection test), design invariants (template test), CS/EN parity (test).
- [x] ROPA and RETENTION updated. Both files are under 350 lines, so the hook did not block them.

## Deviations and gaps
1. `pms recover --since` and `RecoverBookingsSince` are not implemented.
2. `PurgePMSData` is standalone. Until it is wired into the nightly run, the RETENTION rows say rows are kept.
3. No `pms_review` retention row: no such table was found in the migrations I grepped.
4. The admin page lists connected workspaces (`pms_workspace`), not an Ultra plan filter. "Billed apartment delta" is shown as apartments not mapped.
5. Not run: `test_layout_lint_browser.py` and the 390, 768 and 1280 px screenshots (AGENTS rule 10). This is a gap for the owner or the next session.
6. The brief's `-v` flag was dropped from the test command.
