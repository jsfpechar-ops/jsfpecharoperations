# 2179 report

Executor: Haiku 5.5. Status: blocked (checkpoint at 25 tool calls).

Done: steps 1 to 2. Left: steps 3 to 4.

## 1. Files changed

- `go/internal/pgtestdb/pgtestdb.go`: `Open` now calls `ensureTemplate` (sha256 of `migrations_pg/*.sql` names and contents, template `ubyhost_tpl_<12 hex>`), built under `pg_advisory_lock(84291731)`, then clones with `CREATE DATABASE <name> TEMPLATE <tpl>` (retry on `55006`). Names are `ubyhost_t_<pid>_<seq>`. Commit `4c8899575` (step 1).
- `go/internal/pgtestdb/pgtestdb_test.go` (new): isolation test plus 4 parallel subtests. Commit `8c29b6f49` (step 2).

## 2. Commands (last 5 lines)

- `gofmt -l .`: clean (no output).
- `go vet ./...`: exit 0, no findings (only module-download notices).
- `go test -count=1 ./internal/pgtestdb ./internal/web/ai ./internal/web/auth ./internal/ubyport ./internal/doorcodes ./internal/web/properties ./internal/web/guest ./internal/web/cleaning ./internal/pms`: all 9 `ok`. DB tests SKIP: `UBYHOST_TEST_DATABASE_URL` is not set and no Postgres is installed on this VM, so no template was built or cloned.
- `python3 scripts/context_lint.py`: `context lint: OK`, exit 0. Warnings only: `go/internal/web/guest/shell_test.go` is named by open brief 2179 and brief 1720; 20 commits touched `go/` since the last status update.

## 3. Section 7 ticked

- [ ] pgtestdb.go creates/reuses the hashed template under advisory lock and clones with TEMPLATE. Written, not run against a DB.
- [ ] pgtestdb_test.go passes including parallel subtests. Compiles; SKIPs here.
- [ ] All 9 test files use `pgtestdb.Open(t)`. Not started.
- [ ] gofmt, go vet, go test pass with UBYHOST_TEST_DATABASE_URL set. gofmt, vet and compile pass; DB run not done.
- [x] context_lint passes.

## 4. Deviations

- Step 3 not started. The 9 test files use 4 helper shapes. Some helpers are shared with other test code (`guest/shell_test.go` `migrateGuestPool`, `ubyport/claim_test.go` `applyClaimMigrations`). Doing it safely needed about 18 more tool calls, past the 25-call checkpoint.
- Added to step 1 (not in brief text): if migrations fail, `buildTemplate` drops the partial template, so a broken template is never reused. "Verify no connections remain" is a poll of `pg_stat_activity` (up to 2 s) before the advisory unlock.

## 5. Questions

- Each migration change creates a new `ubyhost_tpl_*` database, and old ones are never dropped. Should there be a cleanup policy?
- Step 1 has not run against a real Postgres. Please run `cd go && go test -count=1 -v ./internal/pgtestdb` with `UBYHOST_TEST_DATABASE_URL` set before step 3.

## 6. Owner steps left

- Fresh session: brief 2179 steps 3 and 4 (§4 of the brief).
- Push and PR are not done (no push, no PR, per the executor instructions).
