# 2120 report: Retire Python and delete `App/`

Status: done
Branch: `cursor/retire-python-app-9645`

## What changed

1. **Relocated Go runtime assets, goldens, and Go browser/JS tests out of `App/`:**
   - `App/migrations_pg/` -> `migrations_pg/` (all 31 goose files preserved byte-for-byte, verified by `scripts/migration_guard.py`)
   - `App/app/static/` -> `static/`
   - `App/tests/golden/ubyport/` -> `go/internal/ubyport/testdata/golden/`
   - `App/tests/golden/mail/` -> `go/internal/mail/testdata/submission_problem/`
   - `App/app/site_urls.py` -> `deploy/lightsail/scripts/site_urls.py`
   - Go Playwright layout-lint suites + `test_passkeys_client.cjs` -> `tests/` with minimal `tests/requirements.txt` and psycopg-based `apply_migrations()` replacing `pg_schema.py`
   - Updated `go/Dockerfile`, 80 Go source/test files, and froze the 7 Go parity tests that previously read Python source files
2. **Cleaned up `deploy/lightsail/` and preflight:**
   - Removed Python `mock-ubyport` service from `deploy/lightsail/docker-compose.yml`
   - Deleted `deploy/lightsail/scripts/pg-cutover.sh` and `deploy/lightsail/scripts/ttlock-check.sh`
   - Removed Python/SQLite branches from `lib-docker.sh`, `status.sh`, `smoke-remote.sh`, `pg-restore.sh`, `restore.sh`, `setup-server.sh`, and `.github/workflows/deploy-preflight.yml`; defaulted `UBYHOST_SCHEMA_APPLY=go` in `deploy.sh`
3. **Deleted `App/` and Python packaging, trimmed CI to Go + Postgres + Playwright layout-lint:**
   - Deleted `App/`, `Dockerfile`, `docker-entrypoint.sh`, `render.yaml`, `render_start.sh`, `requirements.txt`, `scripts/design_lint.py`, `scripts/go_jobs_parity.py`, `scripts/go_switch_preflight.sh`, `scripts/e2e/`, `scripts/ci_shard.py`, `.github/ci-weights/`
   - Rewrote `.github/workflows/ci.yml` to 8 jobs (`changes`, `go`, `go-layout-lint`, `shellcheck`, `docker`, `caddy`, `context`, `secrets`)
   - Updated `.github/workflows/deploy-lightsail.yml` required checks and `scripts/merge-pr-on-green.sh` (`MERGE_GUARD_MIN_CHECKS=8`)
   - Updated `scripts/migration_guard.py`, `scripts/context_lint.py`, `AGENTS.md`, and `docs/context/`

## Verification

- `cd go && test -z "$(gofmt -l .)" && go vet ./... && go build ./cmd/ubyhost-web`: **PASS**
- `cd go && UBYHOST_TEST_DATABASE_URL=... go test ./... -count=1`: **PASS — 96/96 packages, 0 failures** (against live PostgreSQL)
- `PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 ... pytest tests/test_go_pages_layout_lint_browser.py tests/test_phase3_guide_layout_browser.py -q -rs` + `ci_junit.py --no-skips`: **PASS — 17/17 passed, 0 failed, 0 skipped**
- `shellcheck -S error deploy/lightsail/scripts/*.sh scripts/*.sh`: **PASS**
- `node --test tests/test_passkeys_client.cjs`: **PASS (19/19)**
- `bash scripts/test_merge_guard_lib.sh`: **PASS**
- `python3 scripts/migration_guard.py origin/main`: **`migration guard: OK`**
- `python3 scripts/context_lint.py`: **`context lint: OK`**

## Remaining owner reminders (server/external)

- Complete the 4 backup/restore proofs in `docs/OPERATIONS.md` (decrypt `.age`, scratch restore, S3/Drive verify, offline SQLite copy) before deleting old SQLite snapshots on the server.
- Day-7 decision on `UBYHOST_RETENTION_AUTOPURGE` (currently 0/dry-run).
- Disable the production Stripe webhook in the Stripe Dashboard (`STRIPE_MODE=off`), add `UBYHOST_DATA_KEYS` if using `/settings/webhooks`, and rotate the leaked Cloudflare + Grafana tokens.
- Keep the archived Python Docker image tag (`ubyhost:python-final-*`) for 30 days before pruning if desired.
