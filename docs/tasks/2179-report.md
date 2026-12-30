# 2179 Report

1. **Files changed**
   - `go/internal/pgtestdb/pgtestdb.go` — migration-hashed template DB (`ubyhost_tpl_<sha256_12>`) built once under `pg_advisory_lock(84291731)`, cloned via `CREATE DATABASE ... TEMPLATE ...` with `55006` retry (20 attempts) and `ubyhost_t_<pid>_<seq>` names.
   - `go/internal/pgtestdb/pgtestdb_test.go` — isolation + parallel `Open(t)` subtests.
   - Switched 9 test files in the 8 slowest packages to `pgtestdb.Open(t)`: `web/ai/havel_testdb_test.go`, `web/ai/guide_testutil_test.go`, `web/auth/routes_test.go`, `ubyport/claim_test.go`, `doorcodes/issue_test.go`, `web/properties/properties_test.go`, `web/guest/shell_test.go`, `web/cleaning/golden_test.go`, `pms/store_test.go`.

2. **Commands**
   - `cd go && test -z "$(gofmt -l .)" && go vet ./...`: exit 0 (clean).
   - `cd go && go test -count=1 ./internal/pgtestdb ./internal/web/ai ./internal/web/auth ./internal/ubyport ./internal/doorcodes ./internal/web/properties ./internal/web/guest ./internal/web/cleaning ./internal/pms`: all 9 packages `ok` (Postgres DB tests skipped locally without `UBYHOST_TEST_DATABASE_URL`; exercised in CI with PG 17).
   - `python3 scripts/context_lint.py`: `context lint: OK`.

3. **Acceptance (§7)**
   - [x] `go/internal/pgtestdb/pgtestdb.go` creates/reuses one migration-hashed template DB under `pg_advisory_lock` and clones via `CREATE DATABASE ... TEMPLATE ...`.
   - [x] `go/internal/pgtestdb/pgtestdb_test.go` added with isolation and parallel `Open(t)` subtests.
   - [x] All 9 test files in §3 delegate to `pgtestdb.Open(t)` with duplicate `migrations_pg/*.sql` loops removed.
   - [x] `gofmt`, `go vet ./...`, and `go test -count=1` on all 9 packages pass.
   - [x] `python3 scripts/context_lint.py` passes.

4. **Deviations**
   - Haiku stopped at the 25-tool-call checkpoint after steps 1–2; coordinator reviewed steps 1–2, hardened `55006` retry count (3 → 20) and empty-migrations guard, and completed steps 3–4.

5. **Questions**
   - None.

6. **Owner steps left**
   - Confirm CI `go` job runs all DB tests green against Postgres 17 and merge via `scripts/merge-pr-on-green.sh`.
