# Architecture map

**Stack**

- Python 3.12, FastAPI, Jinja2 templates, plain JS/CSS (no framework).
- SQLite via `App/app/db.py`.
- APScheduler worker, reportlab PDFs, pyotp, boto3 (SES, S3), icalendar, cryptography (Fernet).
- Versions are in `App/requirements.txt`; the lock is `App/requirements.lock`.

**Production** (`deploy/lightsail/`)

- Lightsail 8 GB, Docker Compose (`deploy/lightsail/docker-compose.yml`) running:
  - `ubyhost-go` (profile `go`): Go web on 8081, in-process scheduler and job poller when `UBYHOST_SCHEDULER=go`.
  - `postgres`, `caddy`, optional `mock-ubyport`.
  - Legacy `ubyhost` / `worker` (Python) retired after brief 1782; SQLite data frozen for rollback only.
- Cloudflare proxy in front, with origin certs.
- Optional host subdomain: `site_urls.py` validates the app/public split and canonical login redirects; public guest links and passkey RP ID stay on the root host. See [deployment](../APP_SUBDOMAIN.md).
- Staging: Render `ubyhost-staging` with mock UbyPort (`render.yaml`).
- CI (`.github/workflows/ci.yml`) runs these jobs: test (ruff, pytest with coverage, dependency audit), smoke, guest-browser, shellcheck, docker, secrets (gitleaks), context.

**Code map** (`App/app/`)

| Area | Files |
|---|---|
| Go port (G1) | `go/cmd/ubyhost-web/` (healthz, metrics, goose, jobs), `go/internal/secure/` (Fernet, itsdangerous, digests; Python parity), `go/internal/schema/` (goose, pending state), `go/internal/imgproc/` (passport q90 + guide 1600px; `x/image`), `go/internal/passportphotos/` (encrypted save; 1597b), `go/internal/guideimport/` (`guide_import` job) |
| App + routes | `App/app/main.py` (routers), `App/app/routes/` (guest, admin, admin_accounts, admin_customers, invoices, stay_fees, exports, signup, legal, privacy_requests, onboarding, onboarding_wizard, api, mail_unsubscribe) |
| Police filing | `App/app/ubyport/` (SOAP client, errors), `App/app/reporting.py` (batches, sweep, state), `App/app/deadlines.py`, `App/app/filing_watchdog.py` |
| Stays and guests | `App/app/icalsync.py` (feeds), `App/app/claim.py` (guest claim), `App/app/housebook.py`, `App/app/validation.py`, `App/app/passport_photos.py` |
| Auth and security | `App/app/auth.py` (accounts, sessions, TOTP), `App/app/login_link.py` (e-mail login links), `App/app/passkeys.py` (WebAuthn), `App/app/security.py`, `App/app/access.py`, `App/app/rate_limit.py`, `App/app/turnstile.py`, `App/app/client_ip.py`, `App/app/env_guard.py` |
| Data | `App/app/db.py`, `App/app/migrations/`, `App/app/retention.py`, `App/app/dsr.py`, `App/app/workspace_export.py` |
| Money | `App/app/invoices.py`, `App/app/invoice_pdf.py`, `App/app/stay_fee*.py`, `App/app/payment_request.py`, `App/app/payment_services.py`, `App/app/payment_links.py`, `App/app/routes/payments.py` |
| Mail | `App/app/mail.py` (SES and outbox), `App/app/mail_notify.py`, `App/app/lifecycle_mail.py` |
| AI | `App/app/ai.py` (one model API door: structured call, usage ledger, feature/key budgets; nothing else imports the SDK) |
| Scheduler | `App/app/scheduler.py`, `App/app/worker.py`, `App/app/alerts.py` |
| Copy (i18n) | `App/app/i18n.py` (guest), `App/app/host_i18n.py` (host, 357 KB: grep it, never read it whole), `App/app/landing_i18n.py`, and the legal `*_i18n.py` files |
| UI | `App/app/contact_phone.py`, `App/app/templates/` (`guest/`; host list filters), `App/app/static/` (`app.js`, host/guest CSS, `vendor/turbo-8.0.13.js`) |

**Large files** (grep, then read ranges only): `App/app/routes/admin.py` (116 KB), `App/app/reporting.py` (100 KB), `App/app/db.py` (69 KB), `App/app/mail_notify.py` (69 KB), `App/app/routes/guest.py` (77 KB).

**Dashboard calendar:** `routes/dashboard_calendar.py` provides bounded, owner-scoped booking data; `_dashboard_calendar.html` and `dashboard-calendar.js`/CSS implement views, selection and dialogs. Manual creation remains in `routes/admin.py`.

**Host Turbo (#709):** With `show_nav`, `base.html` loads Turbo 8; host links swap `<body>`. `app.js` runs `UbyHost.initPage` on `turbo:load`, keeps forms as full loads, and uses `claimNode` / `UbyHost.onPage` so bindings are safe after a swap; mark downloads with `data-turbo="false"`. Details: briefs `0501`–`0508`; tests `test_050*_browser.py`, `test_navigation_prefetch.py`.

**Host property hub:** `apartment_form.html` uses `?view=overview|bookings|settings`; settings select `section=property|guests|reporting|automation|lock`. Guest links and timing are per property; `/apartments#property-summaries` is the cross-property summary.

**Property setup:** `routes/onboarding_wizard.py` serves the eight-step `/apartments/{id}/setup` wizard (0102). Brief 0101 removed the older `/setup*`, `routes/setup_wizard.py`, `/automation` and old settings adapters; `/guest-links` remains for sent lifecycle e-mails.

**Tests:** `App/tests/` (about 240 files). Key guards:

- `App/tests/test_privacy_first.py` (cookies)
- `App/tests/test_no_tracking.py` (CSP)
- `App/tests/test_auth_forms_no_js.py`
- `App/tests/test_guest_browser_e2e.py`
- `App/tests/test_host_geometry.py`

**Numbering**

- Tasks are `docs/tasks/NNNN-*.md`.
- Migrations are `App/app/migrations/NNNN_*.sql`; `0001` is the frozen `db.SCHEMA`.
- Run `python3 scripts/context_lint.py` to get the next free task and migration numbers.
- The historic WP/patch series (WP01–WP33, patches 0001–0034) is done and lives in `docs/archive/UbyHost_workplan/`.
**Cleaning:** `routes/cleaning.py` serves host CRUD/settings and separately token-authorized team views. `cleaning.py` reconciles persisted checkout events and preserves overrides/dismissals. `cleaning_codes.py` provisions permanent property codes in the existing serial door-code worker. Both layouts reuse `dashboard-calendar.js` and the server-rendered `_cleaning_list.html`; no cleaner identities, claims or completion state.

**Operator customers:** `admin_customers.py` and `routes/admin_customers.py` provide a read-only, admin-only customer list and detail with fixed-size keyset pagination, filters and batched active-property counts. Existing account support and billing pages retain all mutations.
