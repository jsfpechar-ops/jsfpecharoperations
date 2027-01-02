# 2184: Wave 0 recovery docs — update `README.md` for Go-only stack and add rollback/migration notes to `docs/OPERATIONS.md`

Status: todo
Depends on: none | Base commit: ce0437133 | Branch: task/2184-wave0-readme-and-rollback-docs
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Remove dangerous Python/SQLite instructions from `README.md` and document accurate Go-only rollback and migration recovery rules in `docs/OPERATIONS.md` as Wave 0 of [go-simplification-jan2027](../plans/go-simplification-jan2027.md), before any feature retirement runs.

## 2. Context

- `App/` (Python) and SQLite were removed in brief `2119` (2026-12-05), yet `README.md` lines 11–128 still say *"Stack: Python 3.12, FastAPI + Jinja2, SQLite (WAL)"*, *"No Go code exists in the repo"*, and instruct operators to run `cd App && .venv/bin/python ...`.
- `go/go.mod` uses Go `1.26.0`, Postgres 17 (`migrations_pg/` applied via Goose in `ubyhost-go migrate apply`), Caddy 2, and Grafana Alloy/cAdvisor/node-exporter (`deploy/lightsail/docker-compose.yml`).
- `deploy/lightsail/scripts/deploy.sh` lines 303–335 apply Goose migrations **before** the new Go slot is healthy and explicitly assume **add-only migrations** so the old slot keeps serving during two-slot deploy and rollback.
- `scripts/rollback-prod.sh` restores `:previous` images and `.deployed-sha` compose/Caddy files, **sourcing the current `/opt/ubyhost/deploy/lightsail/.env`** (it does not roll back `.env` or destructive Goose migrations).
- `docs/PRODUCTION_CHECKLIST.md` line 117 warns: *"Already-accepted prod records stay in the police register. Do not resend them."* Restoring a Postgres backup taken before recent UbyPort filings requires reconciling police-accepted filings before re-enabling live sends.
- `docs/OPERATIONS.md` lines 429–468 (`## Schema migrations`) still open with *"There is no migration framework. The schema in `App/app/db.py`..."*.

## 3. Files

| Path | Action | What |
|---|---|---|
| `README.md` | edit | Rewrite Key facts, Architecture, Quickstart, Running tests, Tech stack, and Repository layout for the live Go 1.26 + PostgreSQL 17 + Goose + Lightsail stack (remove deleted `App/`, Python, SQLite, and Render instructions) |
| `docs/OPERATIONS.md` | edit | Update `## Schema migrations` top section (lines 429–452) to document PostgreSQL + Goose (`migrations_pg/`), the add-only blue/green assumption in `deploy.sh`, and add a short `### Rollback and post-restore UbyPort reconciliation` subsection under `## Backup and restore` |

No other file may change.

## 4. Steps

1. Update `README.md`:
   - Keep the title (`# UbyHost`) and opening 4-line product summary.
   - Replace `## Key facts` with accurate Go-only facts:
     - **Stack:** Go 1.26 (`go/cmd/ubyhost-web`), PostgreSQL 17 (`migrations_pg/`, Goose), Caddy 2, Grafana Cloud monitoring (`alloy`, `cadvisor`, `node-exporter`).
     - **Production:** AWS Lightsail, Docker Compose (`deploy/lightsail/`), Caddy, Cloudflare in front, `ubyhost.com` ([`docs/LIGHTSAIL.md`](docs/LIGHTSAIL.md)).
     - **Staging:** AWS Lightsail (`staging.ubyhost.com`), UbyPort `mock`/`test`, auto-deployed on green `main` ([`docs/DEPLOYMENT.md`](docs/DEPLOYMENT.md)).
     - **Health:** `/healthz` reports liveness and build SHA.
   - Replace `## Architecture (summary)` with a concise 1-paragraph summary of the single Go binary (`ubyhost-go`, two-slot blue/green deploy via `deploy/lightsail/scripts/deploy.sh`), in-process scheduler (`UBYHOST_SCHEDULER=go`), PostgreSQL 17 with daily age-encrypted `pg_dump` + WAL-G backups, and Caddy reverse proxy.
   - Replace `## Quickstart (local)` with accurate Go commands:
     1. `git clone https://github.com/jsfpechar-ops/jsfpecharoperations.git && cd jsfpecharoperations`
     2. Start PostgreSQL 17 locally and export `UBYHOST_DATABASE_URL` (e.g. `postgresql://postgres:ubyhost@127.0.0.1:5432/ubyhost`). Keep local safe defaults: `UBYHOST_UBYPORT_ENV=mock`, `UBYHOST_DEPLOYMENT=local`, `UBYHOST_MAIL_BACKEND=disabled`.
     3. Apply migrations: `cd go && go run ./cmd/ubyhost-web migrate apply --expect-database ubyhost`
     4. Run web + jobs: `cd go && go run ./cmd/ubyhost-web`
   - Replace `## Running tests` with Go unit test command (`cd go && go test ./internal/<pkg>/... -count=1 2>&1 | tail -30`), noting `UBYHOST_TEST_DATABASE_URL` enables Postgres tests, Playwright layout-lint tests live in `tests/`, and `python3 scripts/context_lint.py` checks docs.
   - Replace `## Tech stack` and `## Repository layout` to list the actual top-level directories (`go/`, `migrations_pg/`, `static/`, `tests/`, `deploy/lightsail/`, `.github/workflows/`, `scripts/`, `docs/`) — no `App/`, no SQLite, no Render.
   - Keep `## Documentation index` pointing to existing docs in `docs/` (remove broken `App/` references and the stale `"Migration to Go — proposal only; not started"` bullet).
2. Update `docs/OPERATIONS.md`:
   - In `## Schema migrations` (lines 429–452), replace the stale SQLite `ADDED_COLUMNS` opening with a concise Go/Postgres/Goose section:
     - Schema migrations live in `migrations_pg/` and run via `ubyhost-go migrate apply --expect-database ubyhost` inside `deploy/lightsail/scripts/deploy.sh` **before** the new Go slot becomes healthy.
     - **Add-only rule for normal deploys:** Because the old slot keeps serving until the new slot is healthy, standard deploys require additive migrations (new tables/columns/indexes). Destructive changes (`DROP TABLE`, `DROP COLUMN`, breaking type changes) must **not** ride a standard blue/green deploy; they require a separate maintenance window, a verified backup restore drill, and code that no longer references the dropped object.
     - Keep the existing `migrate-encrypt-doc-fields` paragraph below (lines 453–468) intact as historical/operational context.
   - Under `## Backup and restore` (right after line 665, before `### Proofs before the SQLite rollback path ends`), add a concise `### Rollback image + env pinning and post-restore UbyPort reconciliation` subsection covering:
     1. **Pin image + `.env` together:** A Git tag preserves source only. Before any risky cut, record the deployed commit SHA (`.deployed-sha`) and GHCR image tag (`ghcr.io/jsfpechar-ops/jsfpecharoperations-go:<sha>`) together with an encrypted off-host snapshot of `/opt/ubyhost/deploy/lightsail/.env`. `scripts/rollback-prod.sh` sources the **current** `.env`, so `.env` changes that break the previous binary's startup checks (`validateJobConfig` / `scheduler.Setup`) break rollback unless rolled back in lockstep or avoided via expand/contract releases.
     2. **Post-restore UbyPort reconciliation:** Restoring a Postgres dump taken before recent production UbyPort filings rolls back local `submission`/`guest` rows while the police register still holds those accepted filings. Before re-enabling `UBYHOST_UBYPORT_ENV=prod` / live `submit` after a restore: keep `UBYHOST_UBYPORT_ENV=test` (or `UBYHOST_ENABLE_SCHEDULER=0`), inspect archived Doručenka PDFs/logs and police records for any stay filed after the backup timestamp, mark already-accepted guests as manually filed (never resend accepted batches), and only then restore `UBYHOST_UBYPORT_ENV=prod`.
3. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/`
- `migrations_pg/`
- `deploy/` or `scripts/`
- `AGENTS.md` or `docs/context/` (full doc reset happens later)

## 6. Commands

```bash
rg -n 'No Go code exists|cd App &&|App/app/db\.py|FastAPI' README.md 2>&1 | tail -30
```
Expected: no matches.

```bash
rg -n 'Post-restore UbyPort|add-only|rollback-prod\.sh' docs/OPERATIONS.md 2>&1 | tail -30
```
Expected: matches in `docs/OPERATIONS.md`.

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `README.md` accurately describes the Go 1.26 + PostgreSQL 17 + Goose + Lightsail stack with zero Python/SQLite/Render/`App/` instructions.
- [ ] `docs/OPERATIONS.md` `## Schema migrations` documents `migrations_pg/` Goose apply timing and the add-only blue/green deploy rule.
- [ ] `docs/OPERATIONS.md` documents image + `.env` rollback pinning (`scripts/rollback-prod.sh` reads live `.env`) and post-restore UbyPort filing reconciliation so accepted police filings are never resent.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- `scripts/context_lint.py` reports a broken link or anchor;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2184-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `README.md`
- `docs/OPERATIONS.md`

## Owner steps

1. Review the updated `README.md` and `docs/OPERATIONS.md` recovery notes and merge PR on green via `scripts/merge-pr-on-green.sh`.
