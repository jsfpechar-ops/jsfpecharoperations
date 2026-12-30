# Go Simplification Plan (Mid-January 2027 Low Season)

Owner-confirmed: 2026-12-30. Base commit: `da49042f5`.
Goal: cut unused, zero-traffic, and retired Go features from `main` (archiving everything safely in Git first), shrink background job noise by ~62%, drop ~45 dead Postgres tables after a clean soak period, right-size hosting, rebuild all agent/architecture/ops docs cleanly for the Go-only codebase, and run a clean post-cut design refresh — while keeping 100% of active host and guest workflows intact.

## 1. Production Audit Baseline (2026-12-30, Read-Only)

- **Scale:** 10 `user_account` rows (1 admin, 8 active hosts, 1 inactive host), 14 `apartment` rows, 355 `reservation` rows, 354 `submission` rows, 387 `guest` rows, **58 MB** total Postgres DB.
- **Server load & RAM (Lightsail 8 GB, 2 vCPU, 87d uptime, load `0.02`):**
  - Core stack: `ubyhost-go` 156 MiB (`0.19%` CPU) + `postgres` 116 MiB (`0.03%`) + `caddy` 17 MiB (`0.19%`) + `walg` 3 MiB = **~293 MiB**.
  - Grafana Cloud monitoring (KEPT): `alloy` 172 MiB + `cadvisor` 41 MiB + `node-exporter` 10 MiB = **~223 MiB**.
  - Total live RAM with Grafana = **~516 MiB**.
- **Background jobs (7-day window in `job`):** `push` 10,094 runs (56% of all jobs, for 2 stale subscriptions last seen 2026-11-04), `meta_capi` 1,009 runs (0 `ad_click`), `guide_import` 168 runs (0 completed `guide_item`), `photo_sweep` 14 runs (0 files on disk, 0 `passport_photo_policy`).
- **Python `App/app/`:** Already deleted in brief `2119` (2026-12-05); all 14 live jobs run in Go.
- **Language decision:** Stay on **Go** (1 binary). No Rust port (Go already runs at `0.19%` CPU; Rust would risk UbyPort SOAP/NTLM correctness for negligible RAM gain).

## 2. Safety Rules (Non-Negotiable)

1. **Archive before any removal (Wave 0):** Owner creates a permanent tag and protected branch `archive/v1-full-monolith` on GitHub before merging any removal brief. Nothing is lost; any archived module can be retrieved later (ideally as a separate sidecar binary).
2. **Verify code callers before cutting:** Never rely on 0-row DB tables alone (stateless features like live RÚIAN `suggest_live.go` and ARES write 0 DB rows).
3. **Code removal before schema `DROP TABLE`:** Waves 1–3 delete Go code/routes/jobs first. After 1–2 weeks green in production + a fresh encrypted backup, Wave 4 runs Goose migration `00055` to drop unused Postgres tables.
4. **Tier A protection:** UbyPort filing (`go/internal/ubyport/`), deadlines, and auth remain untouched during Tier B cleanup briefs; any Tier A edit (such as removing `ubyport.QueuePush`) lives in its own dedicated Tier A brief with exact diffs.
5. **One small PR per brief:** Every brief fits one Haiku 5.5 session (<=30 tool calls) with explicit `Depends on` ordering so parallel lanes never collide.

## 3. Locked-In Keep vs. Archive Matrix

### KEEP (Owner-Confirmed & Verified Active)

- **Police filing & guest chasing:** `ubyport`, `validation`, `countries`, `statemachine`, `deadlines`, `watchdog`, `retention`, `headcount`, `guestcontract`, `web/guest` (minus Leon/OCR), `web/stays`, `web/staydetail`, `web/submissions`, `web/housebook`, `web/exports`, live RÚIAN (`ruian/suggest_live.go`, `okres.go`) + ARES, SES mail + reminders + duplicate-guest & double-booking alerts.
- **Guest arrival:** TTLock (`ttlock`, `doorcodes`, permanent `cleaning_code`), `apartmententrycode`, external guide URL (`guide_external_url` + `guide_published` + `guidemail` — used on 7 of 14 apartments).
- **Stay fees & billing:** Full `stayfee*` + guest payment rails (Revolut/cash/QR) + PDFs, `platform_invoice` (`billing*`, `web/billing`), guest `web/invoices` (kept as situational).
- **Host ops, auth, analytics, AI & observability:** iCal sync (`ical`, `calendar`), dashboard + calendar, passkeys (5 owners) + magic links + TOTP, admin customers + impersonation (`web/customers`), public Czech SEO/calculators/signup/legal (`web/public`, `web/onboarding`), **Havel AI chat + actions** (`web/ai/havel_*`, `aigateway`, `anthropic`, `actions`, `trustladder`), **PostHog** (`posthog`), core `internal/team`, `welcomeback`, `policyletter`, and **full Grafana Cloud monitoring (`alloy`, `cadvisor`, `node-exporter`, `obs`)**.

### ARCHIVE OUT OF `main` (Preserved in `archive/v1-full-monolith`)

| Wave | Brief | Area | Verified Proof | Est. Savings |
|---|---|---|---|---|
| Wave 0 | Owner step | Tag & branch `archive/v1-full-monolith` | Safety net before mid-Jan cuts | Zero regret |
| Wave 1 | `2180` | **Meta CAPI** (`internal/metacapi`, `meta_capi` job, `UBYHOST_META_*`) | 0 `ad_click`; owner confirmed cut | ~475 LOC + 1,009 jobs/wk |
| Wave 1 | `2181` | **Lifecycle Mail** (`internal/lifecyclemail`, mail job step, `UBYHOST_LIFECYCLE_MAIL`) | `UBYHOST_LIFECYCLE_MAIL=0`, 0 `lifecycle_mail_sent` | ~956 LOC |
| Wave 1 | `2182` | **Web Push job & routes** (`pushweb`, `pushsend`, `webpush`, `push` job, `/account/push/*`, `/settings/phone` push UI) | 2 stale Nov-4 subs; owner uses SES | ~1,600 LOC + **10,094 jobs/wk** |
| Wave 1 | `2183` *(to draft)* | **Web Push Tier-A cleanup** (`ubyport.QueuePush` + `calendar`/`doorcodes` callers) | Separate Tier A brief after `2182` | Removes dead push inserts |
| Wave 2 | `2184` *(to draft)* | **Passport Photos, OCR & `imgproc`** (`passportphotos`, `photosweep`, `dococr`, `imgproc`, `photo_sweep` job, guest scan routes) | 0 files on disk, 0 `ocr_scan`, 0 `passport_photo_policy`; owner confirmed cut | ~2,300 LOC + `x/image` dep |
| Wave 2 | `2185` *(to draft)* | **Retired Payments** (`internal/payments`, Stripe routes & `stripe_sweep` job) | `UBYHOST_STRIPE_MODE=off`, already retired | ~5,000 LOC |
| Wave 2 | `2186` *(to draft)* | **PMS / Channex / Direct Booking / Inbox / Reviews** (`pms`, `web/pmscal`, `web/pmsweb`, `web/booking`, `web/inbox`, `web/reviews` + unplug PMS hook in `havel_copilot_exec.go`) | All ~20 tables = 0 rows, 0 writes, 0 hits; owner confirmed archive | ~22,500 LOC |
| Wave 2 | `2187` *(to draft)* | **Leon AI & AI Guide Builder** (`leon_*`, `guesthandoff`, `guideimport`, `guide_item`/`guide_photo` UI — keeping `guide_external_url` + Havel chat/actions!) | `leon_enabled`=0, `guide_item` done=0; owner keeps Havel chat/actions only | ~9,500 LOC + 168 jobs/wk |
| Wave 2 | `2188` *(to draft)* | **Havel Non-Chat Agentic Add-ons** (`mcp`, `cmd/ubyhost-mcp`, `briefing`, `intake`, `webhooks`/`domain_outbox`, `agentruntime`, `exceptions`, unused LLM provider env vars) | 0 `domain_outbox` (433k wasted scans), 0 `agent_exception`; owner confirmed Havel chat + actions only | ~5,500 LOC + ~35 env vars |
| Wave 2 | `2189` *(to draft)* | **Small Verified Dead Extras** (`palette`, `web/team` UI, offline `ruian/import.go`) | 1 palette hit, 0 `workspace_member`, 0 `ruian_address` (live RÚIAN kept!) | ~1,600 LOC |
| Wave 3 | `2190` *(to draft)* | **Cut Down Cleaning** (shrink `web/cleaning` 3,813 LOC to lightweight read-only checkout view / iCal export; keep TTLock `cleaning_code`) | 339 auto rows, 0 overrides, 0 notes, 1 active share, 1 cleaning code | ~3,200 LOC + stops 6.6M scans |
| Wave 4 | `2191` *(to draft, Tier A)* | **Postgres `DROP TABLE` migration `00055`** (drop ~45 unused/archived tables after 1–2 weeks green + verified backup) | All tables unreferenced by `main` | 106 → ~60 live tables |
| Wave 5 | Owner infra | **Right-size server (keeping Grafana)** | Full stack + Grafana = ~450–516 MiB RAM | **Hetzner 4 GB (~$5/mo)** or **Lightsail 2 GB ($10–$12/mo)** |
| Wave 6 | `2192`–`2193` *(to draft, Tier C)* | **Fresh Docs, `AGENTS.md`, Orchestrator & Context Reset** (rewrite all stale Python/PMS/AI docs from scratch for the clean Go-only app + archive old plans/briefs) | `AGENTS.md`, `architecture.md`, `known-issues.md`, `workflow.md` still reference deleted `App/app/*.py`, SQLite, and archived features | Zero stale agent context |
| Wave 7 | Post-cut *(to scope after Wave 4)* | **Post-Cut Design & UI Refresh** (`docs/design/design-system.md`, `MASTER.md`, `docs/design/pages/` + host/guest UI polish) | Only touches surviving pages after all cuts land (no wasted UX work on archived features) | Clean, cohesive UI |

## 4. Wave 0 — Owner Pre-Flight (Run Before Any Brief Merges in Mid-Jan)

1. From your local checkout on latest `main`:
   ```bash
   git fetch origin main
   git checkout main && git pull --ff-only origin main
   git tag -a archive/v1-full-monolith -m "Full UbyHost monolith snapshot before Jan 2027 simplification"
   git branch archive/v1-full-monolith
   git push origin archive/v1-full-monolith --tags
   ```
2. In GitHub → Settings → Branches, protect `archive/v1-full-monolith` against deletion/force-push.
3. Take a fresh production backup (`./scripts/backup.sh` and verify S3/WAL-G).

## 5. Production `.env` Changes Paired With Wave 1

When deploying Wave 1 (`2180` + `2182`), remove `meta_capi` and `push` from BOTH `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in `/opt/ubyhost/deploy/lightsail/.env` right before `./scripts/deploy.sh` (the scheduler startup check validates both lists against the active Go job map). Remove `UBYHOST_LIFECYCLE_MAIL` and `UBYHOST_WEB_PUSH` if set.

## 6. Wave 6 — Fresh Docs, `AGENTS.md`, Orchestrator & Context Reset (After Wave 4)

Once Waves 1–4 are merged and soaked, rewrite the repository's markdown docs from scratch for the clean Go-only app so every future orchestrator and executor session starts with accurate, zero-bloat instructions:

- **Agent entry points & workflow:**
  - `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.cursor/rules/agents.mdc` — remove all dead `App/app/*.py`, `App/migrations_pg/`, SQLite, and Python pytest references; point straight to `go/`, `migrations_pg/`, `static/`, `tests/`, and Go test commands.
  - `docs/context/workflow.md`, `docs/context/executor.md`, `docs/context/rules.md`, `docs/context/prompts.md` — streamline orchestrator/executor rules and retire obsolete Python-port rules (`docs/context/go-first.md`).
- **Live context & problem trackers:**
  - `docs/context/architecture.md` — brand-new Go-only code map of the surviving packages, routes, jobs, and Postgres schema.
  - `docs/context/known-issues.md` — audit every open row; close or delete issues belonging to Python or archived modules (PMS, Leon, passport photos, Web Push, Meta CAPI, etc.) so only real live issues remain.
  - `docs/context/test-map.md`, `docs/context/status.md`, `docs/context/decisions.md`, `docs/context/glossary.md` — clean rebuild + compact old entries into `docs/archive/`.
- **Ops, environment, privacy & archive cleanup:**
  - `docs/ENVIRONMENT.md`, `docs/OPERATIONS.md`, `docs/LIGHTSAIL.md` (or Hetzner guide), `README.md` — match the slimmed `.env` (~40–50 vars) and hosting setup.
  - `docs/privacy/ROPA.md`, `docs/privacy/RETENTION.md` — remove archived personal-data tables/processors (passport photos, Web Push, Meta CAPI, PMS/Channex, Leon) so privacy docs match live reality.
  - Move superseded `docs/plans/*.md` and `done` `docs/tasks/` briefs older than 60 days into `docs/archive/` so `docs/` stays clean and `scripts/context_lint.py` stays warning-free.

## 7. Wave 7 — Post-Cut Design & UI Refresh (After Wave 6)

Deliberately scheduled **last**, after all feature cuts and doc resets are finished, so zero design effort is wasted on deleted screens:

- Refresh `docs/design/design-system.md`, `docs/design/MASTER.md`, and `docs/design/pages/` to cover only the surviving core product (Dashboard/Calendar, Property Hub, Stays & Filing, Guest Check-in, TTLock/Entry Codes + External Guide Link, Stay Fees, Invoices, Billing, Settings, Havel drawer, Public SEO/Signup).
- Audit navigation chrome (remove leftover tabs, dead settings links, or empty cards left behind by archived features) and run the full Chromium UX gate (`test_go_pages_layout_lint_browser.py` + 390/768/1280 screenshots) on every refreshed page.
