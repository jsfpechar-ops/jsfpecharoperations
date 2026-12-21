# Environment variable reference

Complete list of environment variables the application and its deploy scripts
read, with defaults and what goes wrong if the value is absent or wrong. This
is the reference; `deploy/lightsail/.env.example` is the working template and
[LIGHTSAIL.md](LIGHTSAIL.md#environment-variables-what-breaks-if-wrong) is the
production runbook.

Every variable here is optional in the sense that the code has a default. That
is not the same as safe: the defaults are tuned for local development, and
several of them (`UBYPORT_ENV=mock`, `MAIL_BACKEND=disabled`,
`PUBLIC_BASE_URL=127.0.0.1`) are actively wrong for a production host.

`App/app/env_guard.py` refuses to start the process on the unsafe combinations
and logs warnings for the merely suspicious ones. Read its output on boot.

## Core

Optional host subdomain: [deployment, exact values and rollback](APP_SUBDOMAIN.md).
`UBYHOST_PUBLIC_BASE_URL` stays public; `UBYHOST_APP_BASE_URL` and
`UBYHOST_APP_DOMAIN` opt in to the separate host portal together.


| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_RUIAN_ENABLED` | `1` | Set `0` to turn off the RÚIAN address suggestions on the property form (only the typed text goes to ČÚZK; nothing is stored). |
| `UBYHOST_RUIAN_URL` | built-in | Override the ČÚZK RÚIAN geocoder URL (unverified default; see `app/ruian.py`). |
| `UBYHOST_RUIAN_IMPORT` | unset | Set `1` to run the monthly ČÚZK address import (Go, table `ruian_address`; the `pg_trgm` step in brief 1700c comes first). Needs `vdp.cuzk.gov.cz`. Off unless exactly `1`; `UBYHOST_RUIAN_ENABLED=0` also stops it. |
| `UBYHOST_DATA_DIR` | `App/data` | Database, secret key, passport photos. Created at import time with mode `0700`. |
| `UBYHOST_DB` | `$UBYHOST_DATA_DIR/ubyhost.db` | Full path override for the SQLite file. `App/scripts/backup_data.sh` honours it too, so if you set one you must set it for the backup script as well. |
| `UBYHOST_SECRET_KEY` | generated once into `$UBYHOST_DATA_DIR/secret_key` | Minimum 32 characters; the process refuses to start if shorter. Signs session/PIN/claim cookies and CSRF tokens, and, while `UBYHOST_DATA_KEY_LEGACY` is on, derives the legacy Fernet key for data at rest. See [OPERATIONS.md](OPERATIONS.md#if-the-secret-key-is-lost-or-rotated). |
| `UBYHOST_DATA_KEYS` | unset | Comma-separated Fernet keys for data at rest, newest first. The first encrypts; all decrypt. Unset means the legacy key derived from `UBYHOST_SECRET_KEY` is the only key. A malformed entry stops the app at startup. Rotate on PostgreSQL with `ubyhost-web reencrypt-data-key` (`go/internal/ops/reencrypt.go`; see [known-issues](context/known-issues.md) K-PG04). |
| `UBYHOST_DATA_KEY_LEGACY` | `1` | Whether the legacy key derived from `UBYHOST_SECRET_KEY` is still tried for decryption. Set `0` only after `ubyhost-web reencrypt-data-key --check` exits 0; refused while `UBYHOST_DATA_KEYS` is empty. |
| `UBYHOST_DEPLOYMENT` | `local` | `local`, `staging` or `production`. Gates real behaviour, not just labels: host CSRF enforcement, Turnstile, SES, and secure cookie flags are all conditional on `production`. |
| `PORT` | `8080` (Lightsail) / Render-supplied | Read by `App/render_start.sh` and `deploy/lightsail/docker-compose.yml`, not by the app. |

## UbyPort integration

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_UBYPORT_ENV` | `mock` | `mock`, `test` or `prod`. Any other value is a fatal startup error. `prod` additionally requires `UBYHOST_DEPLOYMENT=production` and refuses to run on Render. |
| `UBYHOST_ALLOW_PROD_MOCK` | unset | `1` allows a production deployment to start while `UBYHOST_UBYPORT_ENV=mock` (which reports nothing to the police). Unset makes that combination a fatal startup error. |
| `UBYHOST_MOCK_URL` | `http://127.0.0.1:8081/ws_uby/ws_uby.svc` | Endpoint used when `UBYPORT_ENV=mock`. |
| `UBYHOST_UBYPORT_DOMAIN` | `EXRESORTMV` | NTLM domain the police authenticate web-service accounts against. Only change this if the Foreign Police say so. |
| `UBYHOST_UBYPORT_TIMEOUT` | `60` | Per-socket timeout in seconds for each SOAP call. |
| `UBYHOST_MAX_BATCH` | `32` | Guests per `ZapisUbytovane` call. This is the spec ceiling as documented; it is **not** refreshed from `MaximalniDelkaSeznamu` at runtime, despite the Test-connection button displaying the service's current answer. If the police lower the ceiling, lower this by hand. |
| `UBYHOST_SOAP_WSA_HEADER` | unset (`0`) | Set to `1` to add a WS-Addressing `Action` header to every SOAP envelope. Read once at import, so it needs a restart. This is the first thing to try if the service starts returning SOAP faults about addressing; it is otherwise untested and should stay off. |

## Scheduler

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_JOB_QUEUE_KINDS` | empty | PostgreSQL only. For the Go-only scheduler, set this to the same comma-separated active job list as `UBYHOST_GO_JOB_KINDS`. With payments retired, the 14 active kinds are `ical,submit,deadlines,mail,photo_sweep,meta_capi,retention,stay_fee_mail,billing,billing_snapshot,door_codes,posthog,push,guide_import`. `UBYHOST_GO_JOB_KINDS` must match the queue list, and both calendar and submission sweep intervals must be positive. Unknown or mismatched kinds stop startup. The former Python worker queue fallback describes historical mixed-stack behavior, not the cutover configuration. |
| `UBYHOST_GO_JOB_KINDS` | empty | PostgreSQL only. Set to the active Go scheduler plan and keep it identical to `UBYHOST_JOB_QUEUE_KINDS`: `ical,submit,deadlines,mail,photo_sweep,meta_capi,retention,stay_fee_mail,billing,billing_snapshot,door_codes,posthog,push,guide_import` when `UBYHOST_PAYMENTS_RETIRED=1`. Stripe is omitted because the retired-payments plan filters out `stripe_sweep`; payment code and records may remain for retention or rollback. Kinds registered with `registerAlwaysJob` in Go (today `workspace_export`) run in the unified job poller even when omitted here. The `ubyhost-go` service receives only variables listed under its `environment:` in `docker-compose.yml`, not the whole `.env`; Go variables must be passed there. |
| `UBYHOST_SCHEDULER` | unset | PostgreSQL only. Set to `go` for this cutover. `UBYHOST_ENABLE_SCHEDULER=1` enables scheduled work. `UBYHOST_ICAL_POLL_MINUTES` and `UBYHOST_SUBMIT_SWEEP_MINUTES` must both be above 0. The former Python/Go mixed-stack fallback and its rollback instructions are historical; use the Go plan and matching lists above. |
| `UBYHOST_ENABLE_SCHEDULER` | `1` | `0` (or lowercase `false`, `no`) disables scheduled background work, including the Go scheduler when `UBYHOST_SCHEDULER=go`: calendar polling, automatic submission, deadline monitoring, mail, claim-hold expiry and passport-photo sweep. Python worker behavior is historical mixed-stack configuration. |
| `UBYHOST_ROLE` | `web` | Python process role (WP06). `web` serves HTTP and does not start a scheduler; `worker` and `all` are historical mixed-stack roles. For the Go cutover, `ubyhost-go` owns the scheduler while the web service remains HTTP-only. Only one scheduler can run per data directory. |
| `UBYHOST_WEB_WORKERS` | `2` | uvicorn workers in the Docker image's web process (WP32). `4` on the 8 GB / 2 vCPU production server. `docker-entrypoint.sh` and `preflight.sh` refuse anything but 1 to 16. |
| `UBYHOST_WEB_MEM`, `UBYHOST_WORKER_MEM`, `UBYHOST_CADDY_MEM` | `2g`, `1g`, `256m` | Lightsail compose `mem_limit` per container (WP32). Read by `docker compose` from `deploy/lightsail/.env`. Staging on 2 GB: `896m`, `448m`, `128m`. |
| `UBYHOST_ACCESS_LOG` | `1` | `0` stops the app's PII-free access line (`ubyhost.access`). The production image also passes uvicorn `--no-access-log`. See `docs/OPERATIONS.md` § Logs. |
| `UBYHOST_GUEST_LANGS` | `en,cs` | Guest form languages, comma-separated, picked from the browser language. English and Czech are always on. Add `de`, `es`, `fr` only after a native speaker has read that catalog in `App/app/i18n.py` (WP33). |
| `UBYHOST_RETENTION_AUTOPURGE` | `0` | `1`, `true` or `yes` (lowercase) enables purge in production. Keep this at `0` for the first cutover week: the Go retention job then counts the exact row set and deletes nothing. Any other value is a dry run (BE-2, G-D4). |
| `UBYHOST_GO_RETENTION_APPLY` | `0` | Go `retention` job only. Go also requires this flag for live purge outside production. In production, `UBYHOST_RETENTION_AUTOPURGE=1` enables live purge even when this flag is unset. Set `UBYHOST_RETENTION_AUTOPURGE=0` for the first cutover week. The accepted lowercase truthy values are `1`, `true` and `yes`; otherwise the job counts the exact row set and deletes nothing. |
| `UBYHOST_LIFECYCLE_MAIL` | `0` | `1` lets the mail job send the three setup tips to hosts once a day (no property, no calendar, no completed guest). Nothing is sent while `UBYHOST_OPERATOR_NAME`, `_ICO` or `_ADDRESS` is empty, because every tip names the sender. Service mail is not affected (WP12, legal position 2). |
| `UBYHOST_RETENTION_NOTICE_DAYS` | `30` | How far ahead the "records reach the end of their retention period" notice looks. |
| `UBYHOST_AUDIT_RETENTION_DAYS` | `1095` | Audit rows older than this go; `legal_accepted` evidence has its own rule (BE-4, G-D7). |
| `UBYHOST_ALERT_RETENTION_DAYS` | `365` | Resolved alerts older than this go (BE-4, G-D7). |
| `UBYHOST_RATE_LIMIT_RETENTION_HOURS` | `24` | Stale `rate_limit_event` rows older than this go (BE-4, G-D7). |
| `UBYHOST_RESTRICTED_BLOCKS_FILING` | `0` | `1` withholds a restricted (Art 18) record from police filing. Off until counsel confirms the statutory duty permits it (BE-9). |
| `UBYHOST_ICAL_POLL_MINUTES` | `15` | Calendar poll interval. |
| `UBYHOST_ICAL_OPEN_SYNC_MINUTES` | `10` | Opening the dashboard or Stays re-reads calendars checked longer ago than this; `0` turns it off. |
| `UBYHOST_SUBMIT_SWEEP_MINUTES` | `10` | Automatic submission sweep interval. |
| `UBYHOST_HEARTBEAT_URL` | unset | `app/scheduler.py` — pinged after each successful submission sweep. If unset, a dead scheduler is noticed only when someone logs in. |
| `UBYHOST_HEARTBEAT_ICAL_URL` | unset | Pinged after each successful calendar sync (WP07). |
| `UBYHOST_HEARTBEAT_MAIL_URL` | unset | Pinged after each mail run in which every step succeeded (WP07). |
| `UBYHOST_HEARTBEAT_FILING_URL` | unset | Filing watchdog (WP23, `app/filing_watchdog.py`). Pinged on every deadline-job run: `<url>` when no stay is at risk of missing its police deadline, `<url>/fail` when at least one stay with a known reportable guest is (healthchecks.io semantics). Stays with no guest entered never cause `/fail`. Not pinged when the watchdog itself fails. The operator digest of at-risk stays goes to `UBYHOST_OPERATOR_EMAIL`, at most every 72 hours. |

The deadline watch (30 min), guest mail drain (5 min) and passport-photo sweep
(12 h) intervals are not configurable. See
[OPERATIONS.md](OPERATIONS.md#scheduled-jobs) for the full job list.

## Guest-facing

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_PUBLIC_BASE_URL` | `http://127.0.0.1:8080` | Used to build guest permalinks, to match `Origin`/`Referer` on host POSTs, and to decide whether guest cookies get the `Secure` flag. If this is wrong, guest links point at the wrong host and the ownership/claim cookies may be issued without `Secure`. |
| `UBYHOST_DOMAIN` | unset | Expected public hostname. Only used by the startup guard. When it disagrees with `PUBLIC_BASE_URL`, production refuses to start and other deployments get a warning. Production also refuses a `PUBLIC_BASE_URL` that is not `https://`. |
| `UBYHOST_GUEST_PIN` | `1` | `0` removes the PIN gate from every guest route, leaving the permalink token as the only barrier. A production deployment refuses to start with this off. |
| `UBYHOST_GUEST_NOTICE_VERSION` | `1.0` | Version stamped on a guest's notice acknowledgement (BE-5). Bump whenever a `legal_notice_*` / `privacy_*` string in `i18n.py` changes materially. |
| `TURNSTILE_SITE_KEY` | the production widget key in `config.py` | Cloudflare Turnstile site key. |
| `TURNSTILE_SECRET` | unset | Turnstile secret. |
| `TURNSTILE_HOSTNAMES` | unset | Comma-separated hostnames accepted in the Turnstile response. |

Turnstile is **inert unless all three of the `TURNSTILE_*` values are set**.
When it is active, an unreachable Cloudflare fails open a bounded number of
times per address and raises `turnstile_unavailable`.

## Page analytics (PostHog)

| Variable | Default | Notes |
|---|---|---|
| `POSTHOG_PROJECT_API_KEY` | unset | Project API key from PostHog. The public tag is absent until this is set. |
| `POSTHOG_HOST` | `https://eu.i.posthog.com` | PostHog API host (`https` only). US hosts (`us.i.posthog.com`) are ignored. |
| `POSTHOG_ASSETS_HOST` | `https://eu-assets.i.posthog.com` | Host that serves `array.js` (`https` only). US asset hosts are ignored. |

Both hosts default to the EU region. A US API or asset host is refused and the
tag stays off. The tag is rendered **only when `POSTHOG_PROJECT_API_KEY` is set**
and the hosts are valid, and only on the public marketing and legal pages listed
in `app/analytics.py`. Those pages get a CSP that adds the assets host to
`script-src` and the API host to `connect-src`; app, guest and auth pages keep
the strict CSP. `tests/test_umami_guard.py` enforces this.
While it is on, `/privacy` shows the analytics paragraphs with an opt-out and
opt-back-in link (`static/analytics-optout.js`, localStorage key
`ubyhost.analytics.disabled`).

Before you set the key:

1. In PostHog, open **Settings**, then **Project**, then **IP data capture**. Turn on **Discard client IP data**.
2. In the same project settings, find **Cookieless server hash mode** and turn it on. Without it, the cookieless page views are dropped.

## Reverse proxy and client IP

| Variable | Default | Notes |
| --- | --- | --- |
| `CLOUDFLARE_PROXY` | `0` | `1` says Cloudflare fronts the origin (origin certs, Full (strict)). It does **not** grant trust by itself. |
| `UBYHOST_TRUSTED_PROXY_CIDRS` | unset | Comma-separated CIDRs allowed to set `CF-Connecting-IP`. The only source of that trust. |

`CF-Connecting-IP` is believed only when the immediate peer is in
`UBYHOST_TRUSTED_PROXY_CIDRS`. `CLOUDFLARE_PROXY=1` used to imply the whole
private space (loopback, `10/8`, `172.16/12`, `192.168/16`), which let anything
that could reach the origin from a private address — a co-tenant container, a
machine on the office LAN — name its own visitor address and walk past every
per-address rate limit. The app cannot tell a real Caddy peer from any other
private one, so it no longer guesses: set the proxy's network explicitly, for
example `UBYHOST_TRUSTED_PROXY_CIDRS=172.16.0.0/12` for the Docker bridge pool
that `deploy/lightsail` uses. An unset value logs a warning at the first request
that needs it.

If neither is set behind a proxy, every visitor appears to come from the proxy's
address, so all PIN and claim rate limits share a single bucket — one guest
retrying can lock out every other guest, and a brute-force attempt is not
isolated to its source.

## Admin workspace preview

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_IMPERSONATION_MAX_HOURS` | `24` | After this many hours in a host workspace preview, the admin session returns to the admin view. `0` = no limit. |

Platform admins see full guest data and all downloads while previewing; optional reason on open defaults to `support` in the audit log.

## Mail

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_MAIL_BACKEND` | `disabled` | `disabled`, `console` or `ses`. `disabled` also **switches off the claim gate on the guest form**, because there is no way to send the claim link. `ses` is refused unless deployment is production and credentials are complete. |
| `UBYHOST_MAIL_FROM` | unset | Envelope sender; required for `ses`. |
| `UBYHOST_SES_REGION` | `eu-central-1` | |
| `UBYHOST_AWS_ACCESS_KEY_ID` | unset | SES credentials of the IAM user with `ses:SendEmail`. Passed to `ubyhost` and, since 1632, to `ubyhost-go` (with `UBYHOST_MAIL_FROM` and `UBYHOST_SES_REGION`), so Go sends login, email-change confirm and invite mails at once. |
| `UBYHOST_AWS_SECRET_ACCESS_KEY` | unset | SECRET: only in the VM's `.env`. Same services as `UBYHOST_AWS_ACCESS_KEY_ID`. |

## Door codes (TTLock)

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_DOOR_CODES` | `0` | `1`, `true` or `yes` turns the feature on. Off in production until you set it. |
| `UBYHOST_TTLOCK_API_BASE` | `https://euapi.ttlock.com` | TTLock API base URL (EU). |
| `UBYHOST_TTLOCK_CLIENT_ID` | unset | TTLock Open Platform client id. |
| `UBYHOST_TTLOCK_CLIENT_SECRET` | unset | Secret. Set in Lightsail `.env` or Render Environment only, never in git. |
| `UBYHOST_DOOR_CODES_LIVE` | `0` | `1`, `true` or `yes` issues door codes for calendar stays too. Leave off until manual-stay acceptance passes. |
| `UBYHOST_HEADCOUNT_LEAD_LIVE` | `0` | `1`, `true` or `yes` lets a lead guest lower the head count (brief 1095). Leave off until the host notice (H3) is live. |
| `UBYHOST_TTLOCK_MONTHLY_CALLS` | `30000` | Shared monthly API call budget (all hosts). |

**Per-property PIN validity (host UI, not env):** `apartment.door_code_early_hours` and `door_code_late_hours` (0–6 each, default 1; migration `00045`) set how many hours before check-in and after check-out a TTLock code stays active. The legacy `door_code_buffer_hours` (0 or 1) remains for backfill only; saves use the two selects on property settings `section=lock`. Changing either column re-issues upcoming codes via `go/internal/doorcodes/` (`handleMoves`).

On **Render `ubyhost-staging`**, keep `UBYHOST_UBYPORT_ENV=mock`, set
`UBYHOST_DOOR_CODES=1` and the TTLock client id/secret in the dashboard, leave
`UBYHOST_DOOR_CODES_LIVE` off, and use console mail for the door-code PIN. See
[DEPLOYMENT.md](DEPLOYMENT.md#door-codes-on-render-staging).


## Connect payments (direct payments for hosts)

When `UBYHOST_PAYMENTS_RETIRED=1`, Stripe Connect, booking checkout, and guest pay links are off in the app; rows stay in the database. Keep `UBYHOST_STRIPE_*` in the server `.env` dormant for revival, or leave them blank with `UBYHOST_STRIPE_MODE=off`. Disable the Stripe webhook in the Dashboard while retired; host subscription billing (`UBYHOST_BILLING_*`) is separate and stays on.

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_STAY_FEE_GUEST_PAY` | `off` | `on` shows the stay-fee guest payment settings to hosts (fee section of the property editor). `off` disables those controls and makes saves ignore them. Phase 0 has no guest-facing change. |
| `UBYHOST_PAYMENTS_HIDDEN` | `0` | `1` removes Payments and Booking site from host nav and makes `/payments*`, `/booking-sites`, and `/apartments/{id}/booking-site*` answer 404. Database rows and `POST /webhooks/stripe` stay. Stops `expire_requests` in the mail job and the `stripe_sweep` scheduler job. Separate from `UBYHOST_STRIPE_MODE`. Lightsail `deploy/lightsail/docker-compose.yml` must list this under `ubyhost-go` `environment:` or Go ignores it. |
| `UBYHOST_PAYMENTS_RETIRED` | `0` | `1` fully retires direct booking checkout, guest `/pay/*`, and related scheduler jobs (implies hidden). Property pages and iCal feeds stay. Set on the server only after brief 2029 steps 1–4 are merged and deployed. Compose must list this under `ubyhost-go` `environment:` or Go ignores it. |
| `UBYHOST_STRIPE_MODE` | `off` | `off`, `test` or `live`. `off` hides all payment-request UI and endpoints; `test` uses Stripe test keys; `live` uses live keys. Never set `live` before the sandbox checklist and the lawyer sign-off pass. |
| `UBYHOST_STRIPE_SECRET_KEY` | unset | Secret key (`sk_test_...` or `sk_live_...`) matching `UBYHOST_STRIPE_MODE`. Set in Lightsail `.env` or Render Environment only, never in git. Unset means the feature is off even if `UBYHOST_STRIPE_MODE` is set. |
| `UBYHOST_STRIPE_WEBHOOK_SECRET` | unset | Signing secret (`whsec_...`) for the platform webhook endpoint. Unset means webhooks are logged-and-ignored in tests; in `test`/`live` mode an unset value fails verification loudly. |
| `UBYHOST_STRIPE_MONTHLY_API_CALLS` | `50000` | Shared monthly cap on Stripe API calls (all hosts), same guard pattern as `UBYHOST_TTLOCK_MONTHLY_CALLS`. `0` removes the cap. |
| `UBYHOST_GO_PATHS` | unset | Space-separated paths Caddy sends to the Go service (`ubyhost-go`). Unset keeps all traffic on Python (compose sets `/__go_off__`). Never set it to an empty value: Caddy will not start. Put the value in double quotes (`deploy.sh` sources `.env`): `UBYHOST_GO_PATHS="/api/command-palette /dashboard/calendar /payments/qr/*.png"`; `*.png` keeps the QR preview page `/payments/qr/<id>` on Python. A GET or HEAD to a listed path that Go answers with 501 and the header X-Ubyhost-Not-Ported (a page not ported yet) is sent again to Python by Caddy; POST is not, so keep paths whose forms Go does not serve (POST /apartments) off the list. While payments are active (`UBYHOST_PAYMENTS_RETIRED` unset), add `/webhooks/stripe` when booking payments should hit Go (Go handles booking-site events with `site_booking_id` itself). With `UBYHOST_PAYMENTS_RETIRED=1`, leave `/webhooks/stripe` out of the list; the handler answers 200 without processing (brief 2029 step 3). An entry is matched like Caddy's `path` matcher (`caddy_match` in `scripts/go_parity_check.py`): a single star at the end is a prefix match, any other `*` stays inside one path segment and `[0-9]` is one digit, so `/reservations/*[0-9]` is the stay page alone (GET and POST `/reservations/<id>`), never `/reservations/<id>/submit` or `/reservations/submit-ready`. |
| `UBYHOST_AOP_MODE` | `off` | Cloudflare Authenticated Origin Pulls on Caddy (Cloudflare TLS mode only). off: no client certificate. check: ask for one, verify nothing, probe at /__aop_probe. enforce: require a certificate signed by caddy/certs/aop-ca.pem; if Cloudflare does not present it, every request fails. Runbook: docs/CLOUDFLARE.md. |
| `UBYHOST_STRIPE_WEBHOOK_SECRET` (Go service too) | unset | `ubyhost-go` reads the same two Stripe variables as the app (`UBYHOST_STRIPE_MODE`, `UBYHOST_STRIPE_WEBHOOK_SECRET`); set the same values for both services. |

## Guest guide imports (Apify)

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_APIFY_TOKEN` | unset | Apify API token. Unset means imports are off and the guide page says so. Set in Lightsail `.env` or Render Environment only, never in git. |
| `UBYHOST_APIFY_MONTHLY_RUNS` | `40` | Shared monthly cap on Apify actor runs (all hosts). `0` removes the cap. Each run is one listing on Apify's pay-per-result pricing; the cap keeps a month inside the free credit. |
| `UBYHOST_APIFY_TIMEOUT` | `120` | Seconds one actor run may take before Apify stops it. Keep under 300 (Apify's limit for synchronous runs). |
| `UBYHOST_AI_MONTHLY_USD_GUIDE_IMPORT` | `10` (from the Model API section) | Monthly cap for turning fetched listings into draft cards (brief 0348, feature `guide_import`, one model call per import, about 0.002 USD each). `UBYHOST_AI_FEATURES` must list `guide_import`, or fetched imports wait as "Fetched, drafting cards". 3 USD is plenty. |
| `UBYHOST_AI_TEST_EMAILS` | Comma-separated e-mails (any case). While set, only these accounts get Havel, and only properties whose owner is listed get Leon and guide translation (0376). Empty means everyone. |
| `UBYHOST_AI_MONTHLY_USD_LEON`, `UBYHOST_AI_KEY_DAILY_USD_LEON` | `10`, set `0.05` (from the Model API section) | Leon (AI), the guest bot (brief 0350, feature `leon`, key = property id): monthly cap for all properties and the daily cap per property. One message costs 0.0002 to 0.0007 USD (the higher figure when the prompt cache is cold), so 0.05 is at least 70 guest messages per property per day. `UBYHOST_AI_FEATURES` must list `leon`; without it, or past a cap, guests get the "passed to your host" reply and the host a question. |
| `UBYHOST_AI_MONTHLY_USD_GUIDE_TRANSLATE`, `UBYHOST_AI_KEY_DAILY_USD_GUIDE_TRANSLATE` | `2`, `0.05` (defaults in `config._AI_CAP_DEFAULTS`) | Guide cards in the guest's language (brief 0353, feature `guide_translate`, key = property id): monthly cap for all properties and the daily cap per property. A card is translated once per language and cached until the host edits it; one language of a 20-card guide costs about 0.003 USD. `UBYHOST_AI_FEATURES` must list `guide_translate`, or guests read the cards as the host wrote them. |
| `UBYHOST_LEON_STAY_MAX`, `UBYHOST_LEON_QR_MAX` | `20`, `10` | Lifetime cap of model-answered guest messages per stay conversation and per QR-page conversation (brief 0350). Over the cap Leon makes no model call: the message goes to the host as an open question and the guest reads "I've passed your message to your host". |

## Urgent alerts (web push)

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_WEB_PUSH` | `1` | `0`, `false` or `no` switches phone alerts off: nothing is queued or sent, and Settings hides the switch. |

No key to set: the app makes its push signing key (VAPID) on first use and keeps it encrypted with `UBYHOST_SECRET_KEY` in the `settings` table. Rotating the secret key makes a new push key, and every host turns alerts on again in Settings. Outbound: HTTPS POST to the browser's push service only (`fcm.googleapis.com`, `*.push.services.mozilla.com`, `web.push.apple.com`, `*.notify.windows.com`), body end-to-end encrypted.


## Accounts

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_BOOTSTRAP_ADMIN` | `1` | `0` skips creating the first administrator on startup. Use it only on an instance that already has one; with no admin and no bootstrap there is no way in. |
| `UBYHOST_ADMIN_EMAIL` | unset (falls back to `UBYHOST_OPERATOR_EMAIL`) | The address the first administrator logs in with. Their first login link (valid 72 hours) is written once to `$UBYHOST_DATA_DIR/initial_admin_login` with owner-only permissions; on staging it is also written to the service log. |
| `UBYHOST_ADMIN_USERNAME` | `admin` | Internal handle only; nobody types it any more. |

Every account logs in with a single-use link sent to its e-mail address (15
minutes), optionally followed by an authenticator-app code. The only exception
is **`UBYHOST_STAGING_LOGIN_PASSWORD`** on **`UBYHOST_DEPLOYMENT=staging`**
(Render): one shared break-glass password on the login form because staging
uses the console mail backend and does not deliver links. Refused on
production. **`UBYHOST_STAGING_NO_LOGIN=1`** on staging skips login entirely: every visitor is the first administrator and the legal-acceptance screen is skipped (the flag is ignored unless `UBYHOST_DEPLOYMENT=staging`). `UBYHOST_ADMIN_PASSWORD` is no longer read and can be removed from
`.env`.

## Billing (UbyHost's own invoices)

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_BILLING_ENABLED` | `0` | Off: no trial, no banner, no `/predplatne`, every host works as before. On: new hosts get the 30-day trial, then pay by invoice. Hosts without a billing row (the existing "OG" hosts) are never touched. |
| `UBYHOST_BILLING_BANK_ACCOUNT` | unset | ČSOB account in Czech form (`123456789/0300`), printed on every invoice. |
| `UBYHOST_BILLING_IBAN` | unset | The same account as IBAN; the QR Platba on the invoice uses it. No invoice is issued without it. |
| `UBYHOST_BILLING_VAT_STATUS` | `non_payer` | `non_payer` prints "Nejsem plátce DPH"; switch to `payer` only after VAT registration. |

Payments are matched from a ČSOB statement (GPC or CSV) uploaded on `/admin/fakturace`; there is no bank API and no outbound request. The daily `billing` job (06:00) issues invoices, sends reminders 1 and 7 days after the due date and makes an account read-only after 14. UbyPort filing never waits for a payment.

## Operator identity (shown in the UI and legal pages)

| Variable | Default |
| --- | --- |
| `UBYHOST_OPERATOR_NAME` | unset |
| `UBYHOST_OPERATOR_ICO` | unset |
| `UBYHOST_OPERATOR_DIC` | unset |
| `UBYHOST_OPERATOR_ADDRESS` | unset |
| `UBYHOST_OPERATOR_EMAIL` | `support@ubyhost.com` |
| `UBYHOST_OPERATOR_REGISTRY_URL` | unset |

All six must be set for your own deployment. Production refuses to start while the name, IČO or address is empty. Set them only in the server `.env`, never in the repository. Without them the legal pages
will show empty operator details; set `UBYHOST_OPERATOR_REGISTRY_URL` to your
own public-register entry, or the legal pages will name the wrong company.

## Legal document versions

| Variable | Default |
| --- | --- |
| `UBYHOST_TERMS_VERSION` | `1.7` |
| `UBYHOST_PRIVACY_VERSION` | `1.8` |
| `UBYHOST_DPA_VERSION` | `1.8` |
| `UBYHOST_LEGAL_EFFECTIVE_DATE` | `2026-10-05` |

These override the version number displayed and logged against user acceptance.
The document *text* lives in `App/app/terms_i18n.py`,
`privacy_policy_i18n.py` and `dpa_i18n.py`. Overriding a version without
changing the text — or the reverse — silently desynchronises what a host
accepted from what they were shown. Prefer editing the text and the default in
the same commit and leaving these unset.

`UBYHOST_LEGAL_EFFECTIVE_DATE` (ISO `YYYY-MM-DD`) is the one effective date
printed on `/terms`, `/privacy` and `/dpa`; the version beside it is the
configured version above. Terms 1.6, Privacy 1.6 and DPA 1.6 take effect
together, so a host accepts all three on a single `/account/accept` page. Set
the date at release, at least 30 days after hosts are told (Terms § 22), either
here or by changing `LEGAL_EFFECTIVE_DATE` in `App/app/config.py`. A malformed
value stops start-up.

## Model API (Havel and the guest bot)

Plans: [havel-support-assistant](plans/havel-support-assistant.md). Everything is per feature: `havel` (host support assistant), `leon` (guest bot), `guide_import` (the guest bot's imports), `guide_translate` (guide translation for guests). Every model call goes through `App/app/ai.py`.

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_AI_FEATURES` | unset (all off) | Comma list of features that may call the model, for example `havel` or `havel,leon`. A feature not listed shows its no-AI fallback (Havel: quick help and the support form). |
| `UBYHOST_ANTHROPIC_API_KEY` | unset | Anthropic API key, created in the Anthropic Console with its own monthly spend limit. Passed to the SDK explicitly; the SDK's `ANTHROPIC_API_KEY` is not read. Staging first. |
| `UBYHOST_AI_MODEL` | `claude-haiku-5-5` | Model id. Changing it invalidates the prompt cache and needs each feature's test set re-run. |
| `UBYHOST_AI_PROVIDER` | `anthropic` | `mistral` switches every AI feature to Mistral (EU backup, 0334). Set `UBYHOST_MISTRAL_API_KEY` first, update the `UBYHOST_AI_PRICE_*` values from mistral.ai/pricing, and re-run `scripts/havel_eval.py` and Leon's test set. |
| `UBYHOST_MISTRAL_API_KEY` | unset | Mistral API key; used only when the provider is `mistral`. Secret: never in the repo. |
| `UBYHOST_MISTRAL_MODEL` | `mistral-small-latest` | Mistral model id. |
| `UBYHOST_AI_MAX_TOKENS` | `4000` | Ceiling per call; adaptive thinking counts toward it. Callers pass their own lower `max_tokens` (Havel 2500, Leon chat about 800, the import merge up to the ceiling). |
| `UBYHOST_AI_MAX_INPUT_TOKENS` | `60000` (also the hard maximum) | Largest input one request may send, estimated as 1 token per 2 characters. Haiku 5.5 costs 5x more above 100,000 input tokens, so a larger value is ignored. A request over it raises `input_too_large` and is not sent. |
| `UBYHOST_AI_MONTHLY_USD_<FEATURE>` | `10` | Spend cap per feature per calendar month (Prague), e.g. `UBYHOST_AI_MONTHLY_USD_HAVEL`. Today's share is the budget left divided by the days left in the month. |
| `UBYHOST_AI_KEY_DAILY_USD_<FEATURE>` | `0` (off) | Per-key daily cap, e.g. `UBYHOST_AI_KEY_DAILY_USD_LEON=0.50` caps one property's guest bot at 50 cents a day. Havel passes no key. |
| `UBYHOST_AI_PRICE_INPUT`, `UBYHOST_AI_PRICE_OUTPUT`, `UBYHOST_AI_PRICE_CACHE_READ`, `UBYHOST_AI_PRICE_CACHE_WRITE` | `0.10`, `0.50`, `0.01`, `0.125` | USD per million tokens, Anthropic table 2026-10-06. Update when the price changes. |
| `UBYHOST_HAVEL_WEEKLY`, `UBYHOST_HAVEL_MONTHLY` | `8`, `15` | Havel messages per host per calendar week and month. |

To run Havel and Leon on Mistral Small: set `UBYHOST_AI_PROVIDER=mistral`, `UBYHOST_MISTRAL_API_KEY` (secret, server `.env` only), `UBYHOST_MISTRAL_MODEL=mistral-small-latest`, `UBYHOST_AI_MONTHLY_USD_HAVEL=0.05` and `UBYHOST_AI_MONTHLY_USD_LEON=0.05`. Check mistral.ai/pricing and set `UBYHOST_AI_PRICE_*` if it differs from the defaults above. The switch is global: one provider for all AI features. `api.mistral.ai` is Mistral's global endpoint with no location promise, and zero data retention is off until Mistral approves it for the account; the legal texts must not claim EU-only or "not stored" ([mistral-ai](privacy/drafts/mistral-ai.md)). Rollback: set `UBYHOST_AI_PROVIDER` back to `anthropic`.

## Database (PostgreSQL, optional)

`UBYHOST_DATABASE_URL` unset means SQLite (the default). Set it to use PostgreSQL; never set it together with `UBYHOST_DB`. A TCP URL must carry `sslmode=verify-full` (or `require`); a Unix-socket URL (`host=/absolute/dir`) needs no sslmode. The schema is applied only by `App/scripts/pg_schema.py apply`, never at startup.
The `postgres` Compose service has no password and no network; it is reached over the `ubyhost-pgsock` socket volume only.

Production sets the user in `UBYHOST_DATABASE_URL` to `ubyhost_app` (`postgresql://ubyhost_app@/ubyhost?host=/var/run/postgresql`) after the owner runs `scripts/pg-app-role.sh apply`; admin scripts keep the `ubyhost` superuser. No separate variable.

`UBYHOST_GUEST_DATABASE_URL`: the guest program's database URL (plan guest-form-isolation; read from brief 1840 on, unused before). Production: `postgresql://ubyhost_guest@/ubyhost?host=/var/run/postgresql`, after the owner runs `scripts/pg-guest-role.sql` as the superuser. No password (socket trust, as above), so it holds no secret. The role reads `guest_form_snapshot` and inserts into `guest_inbox` only, with at most 3 connections and a 2 s statement timeout.

## Development and test only

| Variable | Default | Notes |
| --- | --- | --- |
| `UBYHOST_ICAL_ALLOW_PRIVATE` | `0` | Allows calendar fetches to private/loopback addresses. Never enable outside tests; the Lightsail preflight script refuses to deploy with it on. |
| `MOCK_UBYPORT_STATE` | `App/mock_ubyport/mock_state.json` | State file for the mock police service. Delete it to reset the mock's duplicate register. |
| `MOCK_UBYPORT_HOST` | `127.0.0.1` | |
| `MOCK_UBYPORT_PORT` | `8081` | |

## Read by the platform, not by us

`RENDER`, `RENDER_SERVICE_ID`, `RENDER_INSTANCE_ID`, `RENDER_EXTERNAL_URL` and
`RENDER_EXTERNAL_HOSTNAME` are inspected by the startup guard to detect a
Render-like environment and refuse live police reporting there. You do not set
them; Render does.

## Read by deploy and backup scripts

| Variable | Default | Used by |
| --- | --- | --- |
| `ACME_EMAIL` | unset | `docker-compose.yml` (Caddy/ACME registration) |
| `UBYHOST_CONTAINER` | unset; the scripts fall back to `docker compose ps` (`lib-docker.sh`) | `deploy/lightsail/scripts/backup*.sh` |
| `UBYHOST_INSTALL_DIR` | `/opt/ubyhost` | `setup-server.sh` |
| `UBYHOST_DEPLOY_USER` | `ubuntu` | `setup-server.sh` |
| `UBYHOST_BACKUP_DIR` | `$UBYHOST_DATA_DIR/backups` | `App/scripts/backup_data.sh` |
| `UBYHOST_SECRET_KEY` | unset | `App/scripts/backup_data.sh` — written into the snapshot when there is no `data/secret_key` file, so an off-site restore can be decrypted |
| `UBYHOST_BACKUP_AGE_RECIPIENT` | unset | `App/scripts/backup_data.sh` — public `age1...` recipient the snapshot is encrypted to. **Required when `UBYHOST_DEPLOYMENT=production`**; the run fails closed without it |
| `UBYHOST_BACKUP_RETENTION_DAYS` | `30` | `App/scripts/backup_data.sh` — snapshots older than this many days are removed; the newest is always kept. Set `7` if the disk fills |
| `UBYHOST_BACKUP_PING_URL` | unset | `deploy/lightsail/scripts/backup.sh` — pinged after each successful daily backup. Required in production: `preflight.sh` refuses to deploy while it is empty. |
| `UBYHOST_PG_ARCHIVE` | `off` | `deploy/lightsail/docker-compose.yml` postgres `archive_mode`. Production sets `on` together with `walg` in `COMPOSE_PROFILES` (runbook: OPERATIONS.md, "WAL-G continuous archiving and point-in-time recovery"). Changing it restarts Postgres. |
| `UBYHOST_WALG_PING_URL` | unset | `deploy/lightsail/scripts/walg-check.sh` — pinged only when archiving is healthy (every 10 minutes); its own dead-man check, separate from the backup one. |
| `UBYHOST_WALG_BACKUP_PING_URL` | unset | `deploy/lightsail/scripts/walg-backup.sh` — pinged after each successful daily WAL-G base backup; a third dead-man check (daily period). |
| `AGE_IDENTITY_FILE` | unset | `restore.sh` — host path to the age private identity used to decrypt an encrypted snapshot; never inside the volume |
| `RESTORE_CONFIRM` | unset | `restore.sh` — `yes` skips the interactive confirmation prompt |
| `UBYHOST_FILING_GUARD_OVERRIDE` | unset | `filing-guard.sh` (run by `preflight.sh` and `pg-restore.sh --file`). `1` prefixed on one command (never `export`ed) lets that run continue on a restored box (`.restored-box` present) with scheduled filing on. Refused when it is in `.env`. Owner only: DISASTER_RECOVERY.md, "Two servers never file at once" |
| `UBYHOST_S3_BUCKET` | unset | `backup-s3.sh` |
| `UBYHOST_S3_PREFIX` | `UbyHost-backups` | `backup-s3.sh` |
| `RENDER_STAGING_DEPLOY_HOOK` | unset (GitHub secret) | `deploy-production.yml` — triggers the Render staging deploy |
| `RCLONE_REMOTE` | `gdrive` | `backup-gdrive.sh` |
| `RCLONE_BACKUP_FOLDER` | `UbyHost-backups` | `backup-gdrive.sh` |
| `SKIP_PUBLIC_SMOKE` | unset | `deploy.sh` — skips the post-deploy public smoke check |

## Observability (Grafana Cloud, profile "monitoring")

Opt-in monitoring stack (brief 0425, docs/OBSERVABILITY.md). The three
containers start only when "monitoring" is in COMPOSE_PROFILES.

| Variable | What breaks if wrong |
|---|---|
| `COMPOSE_PROFILES` | without "monitoring" the stack never starts; a typo in another profile name silently drops that service |
| `GRAFANA_PROM_URL` / `GRAFANA_PROM_USER` / `GRAFANA_PROM_TOKEN` | empty or wrong: alloy cannot remote-write metrics; with "monitoring" in the profile alloy restarts and logs auth errors (nothing else breaks; the app is untouched) |
| `GRAFANA_LOKI_URL` / `GRAFANA_LOKI_USER` / `GRAFANA_LOKI_TOKEN` | empty or wrong: alloy cannot push logs; same restart-and-auth-error symptom, app untouched |
| `UBYHOST_ALLOY_MEM` | too low: the OOM killer restarts alloy; default 512m |
| `UBYHOST_HEARTBEAT_MONITORING_URL` | unset: `scripts/monitoring-watchdog.sh` still prints its checks but nobody is alerted when the monitoring stack silently dies (containers down, remote-write broken, alloy erroring). Set it to a healthchecks.io-style URL: pinged every 15 min when healthy, `<url>/fail` on any failed check. |
| `UBYHOST_LOG_FORMAT` | `json` (production default) or `text`. JSON adds structured `http_request` and `slow_query` lines for Loki; wrong value falls back to text on stderr at startup. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | blank (default): no trace export, zero overhead. Set to `http://alloy:4318` with `GRAFANA_TEMPO_*` filled to ship sampled spans Alloy → Grafana Cloud Tempo (see [OBSERVABILITY](OBSERVABILITY.md)). |
| `OTEL_TRACES_SAMPLER_ARG` | head-sample ratio for routine HTTP when OTel is on; default `0.10`. UbyPort and `job.*` spans are always sampled (`go/internal/obs/otel.go`). |
| `OTEL_SERVICE_NAME` | Tempo `service.name`; default `ubyhost-go`. |
| `GRAFANA_TEMPO_URL` / `GRAFANA_TEMPO_USER` / `GRAFANA_TEMPO_TOKEN` | empty with OTel enabled: alloy cannot forward traces; tracing stays off until all three are set. |

## White-label PMS (UbyHost Ultra / Channex)

Gated white-label channel manager, unified OTA inbox, ARI calendar, and reviews
engine backed by Channex WhiteLabel API v1 (`docs/plans/pms-whitelabel-channex-20261208.md`).
All variables are forwarded as bare keys to `ubyhost-go` and `ubyhost-go-b` in
`deploy/lightsail/docker-compose.yml`. The feature flags default to dark (`0`). `UBYHOST_ULTRA_ENABLED` is the one gate for Ultra; `UBYHOST_PMS_ENABLED` is the PMS runtime it depends on.

| Variable | Default | Purpose |
|---|---|---|
| `UBYHOST_ULTRA_ENABLED` | `0` | **Dark-launch gate for UbyHost Ultra.** Default off: production ships with no Ultra surface. `1` opens every Ultra surface (the Ultra plan on `/predplatne` and its pre-submit disclosure, Ultra orders and plan changes, Ultra capabilities for `ultra`, `UBYHOST_PMS_EMAILS` and the public page, the Ultra sidebar, `/calendar` ARI, `/inbox`, `/reviews`, `/channels`, the Channels strip on apartments). It also needs `UBYHOST_PMS_ENABLED=1`, because Ultra sells PMS service; with either flag off every Ultra route returns `404` and Ultra cannot be ordered. Standard and Max are unchanged either way. Set `1` on staging together with `UBYHOST_PMS_ENABLED=1` and `UBYHOST_CHANNEX_MODE=mock` to test Ultra. |
| `UBYHOST_PMS_ENABLED` | `0` | Master switch (`1` enables Channex webhook intake, background ARI/feed/messaging worker, and Ultra host routes for eligible workspaces; `0` keeps everything dormant and returns `404`). |
| `UBYHOST_PMS_EMAILS` | unset | Comma-separated pilot host email allowlist granted Ultra capabilities when `UBYHOST_ULTRA_ENABLED=1` and `UBYHOST_PMS_ENABLED=1` (in addition to active/trialing `ultra` workspaces). |
| `UBYHOST_ULTRA_PUBLIC` | `0` | `1` serves the public `GET /ultra` marketing page and the `/cenik` cross-link, and opens Ultra sale to every host. Only effective with `UBYHOST_ULTRA_ENABLED=1`; otherwise `/ultra` returns `404`. |
| `UBYHOST_CHANNEX_MODE` | unset | Set to `mock` on staging only. Replaces Channex with an in-memory stand-in (seeded OTA bookings, guest chats, reviews, 60 nights of rates; no outbound calls) and enables the `Simulovat zprávu hosta` button on `/inbox`. Startup refuses it unless `UBYHOST_DEPLOYMENT` is `staging` or `local` and `UBYHOST_UBYPORT_ENV` is not `prod`. |
| `CHANNEX_BASE_URL` | `https://staging.channex.io` | Channex API base URL (`https://staging.channex.io` on staging, `https://app.channex.io` in production). Also sets the `frame-src` origin for the embedded headless Channel iFrame. |
| `CHANNEX_API_KEY` | unset | Channex master account API key (`user-api-key` header). Required for the background PMS worker, ARI outbox, channel provisioning, inbox sending, and `ubyhost-web pms doctor`. |
| `CHANNEX_WEBHOOK_SECRET` | unset | Shared HMAC-SHA256 secret used to verify `x-hmac-signature-256` / `x-hmac-timestamp` on `POST /webhooks/channex`. |
| `CHANNEX_USER_ID` | unset | Channex master account user UUID; incoming `ari` webhook events originating from this user ID are ignored to prevent echo loops. |

