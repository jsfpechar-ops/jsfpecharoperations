# UbyHost

UbyHost automates the Czech Foreign Police (Policie ČR) guest-registration
reporting for short-term rental hosts: it reads booking calendars, collects
guest data, and files the reports through the UbyPort web service.

> Scope note: this README is the entry point. Depth lives in [`docs/`](docs/).
> Items marked `⚠️ UNKNOWN` could not be established from the repository; see
> [`docs/gap-report.md`](docs/gap-report.md).

## Key facts

- **Stack:** Go 1.26 (`go/cmd/ubyhost-web`), PostgreSQL 17 (`migrations_pg/`, applied with Goose), Caddy 2, Grafana monitoring (`alloy`, `cadvisor`, `node-exporter`). Full list: [Tech stack](#tech-stack).
- **Production:** AWS Lightsail, Docker Compose (`deploy/lightsail/`), Caddy, Cloudflare in front, `ubyhost.com` ([`docs/LIGHTSAIL.md`](docs/LIGHTSAIL.md)).
- **Staging:** AWS Lightsail (`staging.ubyhost.com`), UbyPort `mock`/`test`, auto-deployed on green `main` ([`docs/DEPLOYMENT.md`](docs/DEPLOYMENT.md)).
- **Health:** `/healthz` reports liveness and the build SHA.

## Architecture (summary)

One Go binary (`ubyhost-web`, run as the `ubyhost-go` Compose service) serves the
web app. With `UBYHOST_SCHEDULER=go` it also runs the in-process scheduler that
fills the mail outbox, polls iCal feeds and submits to UbyPort. Production deploys
use two blue/green slots (`deploy/lightsail/scripts/deploy.sh`), and Goose
migrations run before the new slot becomes healthy. Data lives in PostgreSQL 17,
backed up as daily age-encrypted `pg_dump` files with daily Drive and S3 copies.
Caddy reverse-proxies traffic to the app. Details: [`docs/architecture.md`](docs/architecture.md).

## Quickstart (local)

Run from the repo root unless noted.

1. Clone: `git clone https://github.com/jsfpechar-ops/jsfpecharoperations.git && cd jsfpecharoperations`
2. Start PostgreSQL 17 locally and export `UBYHOST_DATABASE_URL` (e.g. `postgresql://postgres:ubyhost@127.0.0.1:5432/ubyhost`). Keep the local safe defaults: `UBYHOST_UBYPORT_ENV=mock`, `UBYHOST_DEPLOYMENT=local`, `UBYHOST_MAIL_BACKEND=disabled`.
3. Apply migrations: `cd go && go run ./cmd/ubyhost-web migrate apply --expect-database ubyhost`
4. Run the web app and jobs: `cd go && go run ./cmd/ubyhost-web`

## Running tests

Per `AGENTS.md` and `docs/context/test-map.md`, run only the tests for your change.
Go unit tests, from `go/`:

```bash
cd go && go test ./internal/<pkg>/... -count=1 2>&1 | tail -30
```

Tests that need a real database run only when `UBYHOST_TEST_DATABASE_URL` is set.
Playwright layout-lint tests live in `tests/`. Docs checks: `python3 scripts/context_lint.py`.
CI runs the rest.

## Tech stack

| Area | Component | Version | Source |
|---|---|---|---|
| Runtime | Go | 1.26 | `go/go.mod` |
| Database | PostgreSQL | 17 | `deploy/lightsail/docker-compose.yml` |
| Migrations | Goose (`ubyhost-web migrate apply`) | — | `migrations_pg/`, `deploy/lightsail/scripts/deploy.sh` |
| Jobs | In-process scheduler (`UBYHOST_SCHEDULER=go`) | — | `go/internal/scheduler/` |
| Proxy | Caddy | 2 (alpine, digest-pinned) | `deploy/lightsail/docker-compose.yml` |
| Deploy | Docker Compose, GHCR images, AWS Lightsail | — | `deploy/lightsail/`, `.github/workflows/deploy-lightsail.yml` |
| Monitoring | Grafana Alloy, node-exporter, cAdvisor | v1.10.1 / v1.9.1 / v0.55.1 | `deploy/lightsail/docker-compose.yml` |
| Backups | `backup.sh` pg_dump, age, rclone | n/a | `deploy/lightsail/scripts/backup.sh` |

## Repository layout

```
.
├── AGENTS.md / CLAUDE.md               AI-agent entry points and rules
├── README.md                           this file
├── go/                                 Go 1.26 module (cmd/ubyhost-web, internal/ packages)
├── migrations_pg/                      PostgreSQL schema migrations (Goose)
├── static/                             static assets
├── tests/                              Playwright layout-lint and browser tests
├── deploy/lightsail/                   production Compose, Caddy, deploy and backup scripts
├── .github/workflows/                  CI, deploy, backup restore drill, security
├── scripts/                            repo-level tools (context lint, merge helper)
└── docs/                               documentation (see index below)
```

## Documentation index

- [Architecture](docs/architecture.md) — topology, flows, data model, jobs, auth, deployment.
- [Runbook](docs/runbook.md) — deploy, rollback, migrations, backups, monitoring, failure modes.
- [Compliance](docs/compliance.md) — personal data, retention, deletion, residency, subprocessors.
- [Performance](docs/performance.md) — load, bottlenecks, scaling levers.
- [Limitations](docs/limitations.md) — technical debt, deferred work, fragile areas.
- Official vendor links: [docs/integrations/REFERENCES.md](docs/integrations/REFERENCES.md). Integrations: [UbyPort (Police)](docs/integrations/ubyport-police-api.md), [iCal feeds](docs/integrations/ical-feeds.md), [Amazon SES](docs/integrations/ses-email.md), [Stripe](docs/integrations/stripe.md), [TTLock](docs/integrations/ttlock.md), [AI models](docs/integrations/ai-models.md).
- Gap report: [docs/gap-report.md](docs/gap-report.md) — every `⚠️ UNKNOWN`, grouped by importance.
- Existing repo docs (authoritative detail, kept in place): [OPERATIONS](docs/OPERATIONS.md), [LIGHTSAIL](docs/LIGHTSAIL.md), [DEPLOYMENT](docs/DEPLOYMENT.md), [ENVIRONMENT](docs/ENVIRONMENT.md), [SECURITY](docs/SECURITY.md), [UBYPORT_CORE](docs/UBYPORT_CORE.md), [SES](docs/SES.md), [TTLOCK](docs/TTLOCK.md), [privacy/RETENTION](docs/privacy/RETENTION.md), [privacy/ROPA](docs/privacy/ROPA.md).

## License and contact

- License: `App/LICENSES/` exists; the top-level license file is `⚠️ UNKNOWN` — check `App/LICENSES/` and the repo root.
- Maintainer / contact: `⚠️ UNKNOWN — needs human input`. The repo names `josef@ubyhost.com` (`render.yaml`, admin email) and `support@ubyhost.com` (`App/app/config.py:276`) but does not state a maintainer policy. See [`SECURITY.md`](SECURITY.md) for vulnerability reporting.
