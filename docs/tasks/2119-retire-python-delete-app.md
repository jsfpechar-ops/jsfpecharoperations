# 2119: Retire Python and delete `App/` (Go-only repository, CI and deploy)

Status: in-progress
Depends on: #1319 (Go cutover deployed and soaked 7+ days in production) | Base commit: 9ab2860b9 | Branch: cursor/retire-python-app-9645
Executor: Cloud Agent (owner requested "write the briefs and implement all of it in one big pr")
Tier: A (migrations move, deploy scripts, CI, deletion of `App/`)

## 1. Objective

Complete the Python and SQLite retirement in one PR after the green week-later Go-cutover check on production:
1. Move Go's runtime assets (`migrations_pg/`, `static/`), golden fixtures (`go/internal/ubyport/testdata/golden/`, `go/internal/mail/testdata/submission_problem/`), and Go's browser/JS tests (`tests/`) out of `App/`.
2. Decouple the remaining 7 Go parity tests from reading Python source files.
3. Remove legacy Python/SQLite branches and scripts from `deploy/lightsail/`, `.github/workflows/`, and `scripts/`.
4. Delete `App/`, root Python packaging/Docker files, and obsolete Python-only scripts, and update `AGENTS.md` and `docs/context/` so `context_lint.py` passes cleanly.

## 2. Context

Production has been running Go-only (`ubyhost-go` / `ubyhost-go-b`, Caddy routing 100% to Go, Postgres + WAL-G + encrypted nightly backups) with zero errors, zero panics, 13/13 UbyPort filings OK, 60/60 mails sent, and all 14 job kinds healthy. Payments are retired (`STRIPE_MODE=off`). Supersedes [1479](1479-delete-sqlite-runtime.md) and [1476](1476-end-sqlite-rollback-path.md).

## 3. Files

| Path | Action | What |
|---|---|---|
| `migrations_pg/**` | move | relocated from `App/migrations_pg/` |
| `static/**` | move | relocated from `App/app/static/` |
| `go/internal/ubyport/testdata/golden/**` | move | relocated from `App/tests/golden/ubyport/` |
| `go/internal/mail/testdata/submission_problem/**` | move | relocated from `App/tests/golden/mail/` |
| `tests/**` | move/create | Go Playwright layout-lint tests + `test_passkeys_client.cjs` + `tests/requirements.txt` |
| `go/Dockerfile`, `go/**` | edit | point to `migrations_pg/`, `static/`, moved testdata; freeze 7 parity tests |
| `deploy/lightsail/**` | edit/delete | remove Python/SQLite branches, `mock-ubyport`, `pg-cutover.sh`, `ttlock-check.sh`; move `site_urls.py` |
| `.github/workflows/ci.yml`, `deploy-lightsail.yml`, `deploy-preflight.yml` | edit | Go + Postgres + Playwright layout-lint CI only; update required checks |
| `scripts/**` | edit/delete | update `context_lint.py`, `migration_guard.py`, `merge-pr-on-green.sh`; remove Python parity scripts |
| `App/**`, `Dockerfile`, `docker-entrypoint.sh`, `render.yaml`, `render_start.sh`, `requirements.txt` | delete | remove retired Python application and packaging |
| `AGENTS.md`, `docs/context/**` | edit | Go-only paths, test commands, status, decision record |
| `docs/tasks/2119-report.md` | create | verification report (§9) |

## 4. Steps

1. Relocate `App/migrations_pg/` -> `migrations_pg/`, `App/app/static/` -> `static/`, golden fixtures -> `go/internal/*/testdata/`, Go browser/JS tests -> `tests/`, and `App/app/site_urls.py` -> `deploy/lightsail/scripts/site_urls.py`.
2. Update `go/Dockerfile` and all Go source/test references; freeze the 7 Python-reading Go tests.
3. Clean up `deploy/lightsail/` (`docker-compose.yml` and scripts) to Go + Postgres only.
4. Delete `App/`, root Python files, and obsolete Python scripts; update `.github/workflows/` and `scripts/`.
5. Update `AGENTS.md`, `docs/context/`, and `docs/tasks/2119-report.md`; run all local checks.

## 5. Do not touch

Production `.env` or server state; UbyPort filing XML/transport logic (`go/internal/ubyport/` behavior); existing SQL contents of `migrations_pg/00001`..`00031`.

## 6. Commands

- `cd go && gofmt -l . && go vet ./... && go test ./... -count=1 && go build ./cmd/ubyhost-web`
- `node --test tests/test_passkeys_client.cjs`
- `bash scripts/test_merge_guard_lib.sh`
- `bash -n deploy/lightsail/scripts/*.sh scripts/*.sh`
- `python3 scripts/context_lint.py`
- `python3 scripts/migration_guard.py origin/main`

## 7. Acceptance

- `App/` and root Python runtime/Docker files are deleted.
- `cd go && go test ./... -count=1` and `go build ./cmd/ubyhost-web` pass cleanly.
- `node --test tests/test_passkeys_client.cjs` passes.
- `python3 scripts/context_lint.py` and `python3 scripts/migration_guard.py origin/main` pass with 0 errors.
- `.github/workflows/ci.yml` and `.github/workflows/deploy-lightsail.yml` agree on required check names and run Go + Postgres + Go layout-lint only.

## 8. Stop and ask

Stop if a Go test or Go Dockerfile asset cannot be decoupled without changing production runtime behavior.

## 9. Report

`docs/tasks/2119-report.md`: commits, command outputs, remaining owner reminders (backup proofs, offline SQLite deletion, server image prune).
