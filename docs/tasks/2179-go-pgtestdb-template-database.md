# 2179: Pre-migrated Postgres template database in pgtestdb + top 8 slowest Go packages

Status: blocked
Depends on: none | Base commit: 3286e4839 | Branch: task/2179-go-pgtestdb-template-db
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Make `go/internal/pgtestdb.Open` clone a single pre-migrated Postgres template database (`CREATE DATABASE ... TEMPLATE ...`) instead of re-executing every file in `migrations_pg/*.sql` on every test, and switch the 8 slowest Go test packages to `pgtestdb.Open`. This cuts Go test time both in CI and locally with identical per-test database isolation.

## 2. Context

- Currently `go/internal/pgtestdb/pgtestdb.go` and ~80 copy-pasted test helpers each run `CREATE DATABASE` followed by looping over all 31+ `migrations_pg/*.sql` files on every test function.
- The 8 slowest Go packages account for >60% of total `go test ./...` CPU time:
  `internal/web/ai` (252s), `internal/web/auth` (252s), `internal/ubyport` (195s), `internal/doorcodes` (113s), `internal/web/properties` (103s), `internal/web/guest` (94s), `internal/web/cleaning` (93s), `internal/pms` (89s).
- Verbatim anchor in `go/internal/pgtestdb/pgtestdb.go`:
  `func Open(t *testing.T) *pgxpool.Pool {` creates `ubyhost_go_pms_<nanos>`, connects to it, and loops over `migrations_pg/*.sql`.
- Because `go test ./...` runs multiple package test binaries in parallel against the same Postgres server, template creation MUST be safe across both goroutines (in-process `sync.Mutex`) and separate OS processes (Postgres session advisory lock `pg_advisory_lock` on the admin connection).
- Postgres forbids `CREATE DATABASE ... TEMPLATE <tpl>` while any session is still connected to `<tpl>`. After applying migrations to `<tpl>`, close the connection to `<tpl>` cleanly before releasing the advisory lock.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pgtestdb/pgtestdb.go` | edit | Build/reuse one migrated template DB (`ubyhost_tpl_<sha256_12>`) under `pg_advisory_lock`, then `CREATE DATABASE <name> TEMPLATE <tpl>`. |
| `go/internal/pgtestdb/pgtestdb_test.go` | create | Verify two `Open(t)` calls get isolated migrated DBs and concurrent calls don't race. |
| `go/internal/web/ai/havel_testdb_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/web/ai/guide_testutil_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/web/auth/routes_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/ubyport/claim_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/doorcodes/issue_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/web/properties/properties_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/web/guest/shell_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/web/cleaning/golden_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |
| `go/internal/pms/store_test.go` | edit | Delegate DB creation/migration to `pgtestdb.Open(t)`. |

No other file may change.

## 4. Steps

1. **Upgrade `go/internal/pgtestdb/pgtestdb.go`:**
   - Compute a deterministic template DB name from the sorted filenames and SHA-256 of all `migrations_pg/*.sql` files: `ubyhost_tpl_<first 12 hex chars>`.
   - Add `ensureTemplate(ctx, base string) (string, error)`:
     - Guard with a package-level `sync.Mutex` + cached `readyTpl` string so subsequent calls in the same binary skip even checking Postgres.
     - Connect to `base`, acquire `SELECT pg_advisory_lock(84291731)` (defer `pg_advisory_unlock`).
     - Check `SELECT 1 FROM pg_database WHERE datname = $1`. If it already exists, cache and return it.
     - Otherwise `CREATE DATABASE <tpl>`, open a single `pgx.Conn` to `<tpl>`, apply all `-- +goose Up` sections in sorted order, **close** that conn (and verify no connections remain), then mark `ALTER DATABASE <tpl> IS_TEMPLATE true` (optional, or just keep it disconnected) and return `<tpl>`.
   - In `Open(t *testing.T)`:
     - Call `ensureTemplate(ctx, base)`.
     - Use a collision-free unique DB name (`fmt.Sprintf("ubyhost_t_%d_%d", os.Getpid(), seq.Add(1))` with `atomic.Int64`) instead of `UnixNano()` alone.
     - Run `CREATE DATABASE <name> TEMPLATE <tpl>` (retry up to 3 times with short backoff if Postgres briefly reports template-in-use `55006`).
     - Keep `t.Cleanup` closing the pool and running `DROP DATABASE IF EXISTS <name> WITH (FORCE)`.
2. **Add `go/internal/pgtestdb/pgtestdb_test.go`:**
   - Test that two calls to `pgtestdb.Open(t)` see migrated tables (e.g. `user_account`) and are isolated from each other, and that parallel subtests calling `Open(t)` succeed without error.
3. **Switch the 8 slowest packages to `pgtestdb.Open(t)`:**
   - In each of the 9 test files listed in §3, replace the local `CREATE DATABASE` + `migrations_pg/*.sql` loop with `pgtestdb.Open(t)` (keeping any package-specific seeding or `t.Cleanup` logic intact, and removing now-unused imports).
   - If any of the 9 files also records `goose_db_version` rows or needs the DB URL string, preserve that behavior (e.g. `pool.Config().ConnString()`).
4. **Run targeted `go test` on `pgtestdb` and the 8 migrated packages**, plus `gofmt`, `go vet`, and `scripts/context_lint.py`.

## 5. Do not touch

- Do not touch `.github/workflows/ci.yml`, `migrations_pg/`, or any test file outside §3 (remaining ~70 smaller test helpers can be migrated in a follow-up brief).
- Do not change production SQL or test assertions.
- Do not add any Go module dependency.

## 6. Commands

```bash
cd go && test -z "$(gofmt -l .)" && go vet ./... 2>&1 | tail -30
cd go && go test -count=1 ./internal/pgtestdb ./internal/web/ai ./internal/web/auth ./internal/ubyport ./internal/doorcodes ./internal/web/properties ./internal/web/guest ./internal/web/cleaning ./internal/pms 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `go/internal/pgtestdb/pgtestdb.go` creates/reuses one migration-hashed template DB under `pg_advisory_lock` and clones via `CREATE DATABASE ... TEMPLATE ...`.
- [ ] `go/internal/pgtestdb/pgtestdb_test.go` passes including parallel `Open(t)` subtests.
- [ ] All 9 test files in §3 use `pgtestdb.Open(t)` with no duplicate `migrations_pg/*.sql` loop.
- [ ] `gofmt`, `go vet ./...`, and `go test -count=1` on `pgtestdb` + all 8 migrated packages pass (with `UBYHOST_TEST_DATABASE_URL` set).
- [ ] `python3 scripts/context_lint.py` passes.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`, see executor.md);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2179-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/internal/pgtestdb/pgtestdb.go` — verify template DB connection is fully closed before `pg_advisory_unlock` and `55006` retry handles parallel `CREATE DATABASE ... TEMPLATE` cleanly.

## Owner steps

1. Open the PR for `task/2179-go-pgtestdb-template-db` and confirm CI `go-test` shards pass faster with 0 failures.
2. Merge via `scripts/merge-pr-on-green.sh`.
