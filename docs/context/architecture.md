# Architecture map

**Stack**

- Go 1.26 (`go/`), `net/http` + `html/template`, plain JS/CSS (`static/`, Turbo 8 for host nav).
- PostgreSQL 17 (`pgxpool`), goose migrations in `migrations_pg/`.
- In-process scheduler & job queue (`UBYHOST_SCHEDULER=go`), PDFs (`gopdf`), WebAuthn (`go-webauthn`), OTel (`go/internal/obs`).
- Python runtime (`App/`) and SQLite were retired in 2119.

**Production** (`deploy/lightsail/`)

- Lightsail 8 GB, Docker Compose (`deploy/lightsail/docker-compose.yml`): `ubyhost-go` / `ubyhost-go-b` (blue/green slots, port 8081, in-process scheduler), `postgres`, `walg`, `caddy`, `alloy`, `cadvisor`, `node-exporter`.
- Cloudflare proxy in front, with origin certs.
- Optional host subdomain: `deploy/lightsail/scripts/site_urls.py` validates the app/public split; public guest links and passkey RP ID stay on the root host. See [deployment](../APP_SUBDOMAIN.md).
- CI (`.github/workflows/ci.yml`) runs: `changes`, `go` (fmt/vet/test/build + passkeys JS + merge-guard), `go-layout-lint` (Playwright UX gate), `shellcheck`, `docker` (Go image), `caddy`, `context`, `secrets` (gitleaks).

**Code map** (`go/`)

| Area | Files |
|---|---|
| Entrypoint & wiring | `go/cmd/ubyhost-web/` (mux, healthz, metrics, goose `migrate`, jobs, ops subcommands) |
| Host/guest/public web | `go/internal/web/` (auth, stays, staydetail, properties, invoices, stayfees, cleaning, housebook, guest, public, billing, customers, onboarding, exports, privacy, settings, ai, staticfiles; **Ultra-only:** `inbox/`, `pmsweb/`, `reviews/`, Ultra `Today` in `hostweb/`) |
| White-label PMS (Ultra) | `go/internal/pms/` + `go/internal/pms/channex/` (ARI outbox, booking ingest, webhooks, provisioning); wired in `go/cmd/ubyhost-web/register_pms.go` (`POST /webhooks/channex`, background `pms_worker` when `UBYHOST_PMS_ENABLED=1`). Product/env: [ENVIRONMENT](../ENVIRONMENT.md#white-label-pms-ubyhost-ultra--channex); plan: [pms-whitelabel-channex](../plans/pms-whitelabel-channex-20261208.md); shipped scope: [pr1463-release-scope](../tasks/pr1463-release-scope.md). |
| Police filing | `go/internal/ubyport/` (SOAP client, outcome, sweep, claim, UNL `BuildUNL`), `go/internal/deadlines/`, host UNL download `go/internal/web/exports/unl.go` |
| Stays, locks, iCal | `go/internal/ical/`, `go/internal/doorcodes/`, `go/internal/ttlock/`, `go/internal/calendar/`, `go/internal/apartmententrycode/` |
| Auth & security | `go/internal/secure/` (Fernet, itsdangerous, digests), `go/internal/session/`, `go/internal/hostweb/`, `go/internal/turnstile/` |
| Data & retention | `migrations_pg/`, `go/internal/schema/`, `go/internal/retention/`, `go/internal/exports/` |
| Mail & notifications | `go/internal/mail/` (outbox + `SendNow`), `go/internal/mailnotify/` (`RenderShell` warm stationery for every HTML mail), `go/internal/mailjob/` (scheduler steps), `go/internal/lifecyclemail/`, `go/internal/pushsend/`, `go/internal/webhooks/`; 5-minute `mail` job in `register_job_mail.go` drains `email_outbox` |
| AI & MCP | `go/internal/aigateway/`, `go/internal/web/ai/`, `go/internal/guideimport/`, `go/internal/mcp/` |
| Observability | `go/internal/obs/` (JSON `slog`, W3C `trace_id`, Prometheus histograms, opt-in OTel) |
| Static assets | `static/` (`app.js`, `passkeys.js`, host/guest CSS, `vendor/turbo-8.0.13.js`) |

**Tests:** `go/.../*_test.go` (Go unit + Postgres integration tests) and `tests/` (Playwright layout-lint UX gate + `test_passkeys_client.cjs`).

**Runbooks:** production logs, metrics and tracing — [OBSERVABILITY](../OBSERVABILITY.md); Havel Copilot and MCP actions — [MCP](../MCP.md); SES credentials and deliverability — [SES](../SES.md); Channex/Ultra flags and staging mock — [ENVIRONMENT](../ENVIRONMENT.md#white-label-pms-ubyhost-ultra--channex).

**Numbering:** Tasks `docs/tasks/NNNN-*.md`; goose migrations `migrations_pg/NNNNN_*.sql`. Run `python3 scripts/context_lint.py` for next free numbers. Historic WP01–WP33 / patches 0001–0034 live in `docs/archive/UbyHost_workplan/`.
