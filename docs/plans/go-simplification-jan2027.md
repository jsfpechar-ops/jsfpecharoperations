# Go Simplification Plan (January 2027 — Revised)

Owner-confirmed: 2026-12-30. Revised after engineering/ops/product review: 2027-01-02 (base commit `ce0437133`).
Goal: keep the single Go monolith and narrow UbyHost around reliable Czech guest registration and police (UbyPort) filing — retiring genuinely unused features one reversible release at a time, cutting ~11,103 wasted weekly Push + Meta job runs, and fitting every implementation step into small Haiku 5.5 briefs (<=30 tool calls, <=60k tokens). Destructive schema drops, hosting right-sizing, and the UI redesign are held as separate decisions.

## 1. Production Audit Baseline (Plan Figures, 2026-12-30)

- **Scale:** 10 `user_account` rows (1 admin, 8 active hosts, 1 inactive host), 14 `apartment` rows, 355 `reservation` rows, 354 `submission` rows, 387 `guest` rows, **58 MB** total Postgres DB.
- **Server load & RAM (Lightsail 8 GB, 2 vCPU, load `0.02`):**
  - Core stack: `ubyhost-go` 156 MiB (`0.19%` CPU) + `postgres` 116 MiB (`0.03%`) + `caddy` 17 MiB (`0.19%`) + `walg` 3 MiB = **~293 MiB**.
  - Grafana Cloud monitoring (KEPT): `alloy` 172 MiB + `cadvisor` 41 MiB + `node-exporter` 10 MiB = **~223 MiB**.
  - Total live RAM with Grafana = **~516 MiB**.
- **Background jobs (7-day window in `job`):** `push` 10,094 runs (56% of all jobs, for 2 stale subscriptions last seen 2026-11-04), `meta_capi` 1,009 runs (0 `ad_click`), `guide_import` 168 runs (0 completed `guide_item`), `photo_sweep` 14 runs (0 files on disk, 0 `passport_photo_policy`).
- **Python `App/app/`:** Already deleted in brief `2119` (2026-12-05); all live jobs run in Go.
- **Language decision:** Stay on **Go** (single binary).

## 2. Non-Negotiable Safety & Release Rules

1. **Wave 0 before any feature cut:** Fix the staging deploy CI gate (`2183`), update stale Python-era `README.md` and rollback/recovery runbook (`2184`), create and protect `archive/v1-full-monolith`, pin the live deployed image + matching `.env` separately, and rehearse a staging deploy + rollback.
2. **Every production cut is reversible at image, `.env`, and queue levels:**
   - Never delete a job kind from both code and `.env` in a single release (`job_config.go` rejects unknown kinds in `.env`, while the previous binary's `scheduler.Setup` rejects an `.env` missing that kind, and `scripts/rollback-prod.sh` sources the live `.env`).
   - Retire scheduled job kinds in **two releases (expand/contract)**:
     - **Phase A:** Unschedule the kind in `scheduler.Plan`, keep a **no-op drain handler** in `register_jobs.go` (`drainedJobKinds`), and do **not** edit `UBYHOST_GO_JOB_KINDS` / `UBYHOST_JOB_QUEUE_KINDS` in `.env`. Rolling back to the previous image works with zero `.env` edit, and any pending/leased rows in `job` drain cleanly to `done_at` (`jobs.Purge` never removes open rows).
     - **Owner `.env` cut (after Phase A is live and 0 open rows remain):** Remove the kind from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` (Phase A boots cleanly with or without the kind in `.env`, and is now the rollback target).
     - **Phase B:** Remove the no-op drain handler, interval, queue label, and compose vars.
   - Keep `UBYHOST_WEB_PUSH=0` explicitly pinned until Tier-A `2187` removes `ubyport.QueuePush` (`go/internal/ubyport/notify.go` treats an unset flag as **enabled**). Preserve all SES filing, cancellation, and door-code email alerts.
3. **Production cut gate & soak criteria:** Each production cut requires green CI, a green staging deploy of the exact commit SHA, and a verified rollback. Run the staging compliance acceptance path: calendar import → guest registration → UbyPort test filing → Doručenka & house book + manual UNL fallback, SES failure alerts, and TTLock issue/revoke. During soak, watch filing age, missed/duplicate submissions, mail failures, and backup freshness; any regression pauses the next cut. With ~8 active hosts, quiet days alone do not prove untested workflows.
4. **Tier A protection & Haiku 5.5 sizing:** UbyPort filing (`go/internal/ubyport/`), deadlines, and auth stay untouched during Tier B cleanup briefs. Every brief must fit one Haiku 5.5 session (<=30 tool calls, <=60k tokens); large Wave 2/3 cuts must be split into small sequential briefs.
5. **No schema drops in Waves 1–3:** `deploy/lightsail/scripts/deploy.sh` runs Goose migrations before the new slot is healthy under an add-only assumption. Schema deletion (`00055`) is **blocked** pending a full caller/FK/`workspace_delete.go`/retention inventory, a separate maintenance plan, an encrypted restore drill, and a post-restore UbyPort filing reconciliation procedure (so police-accepted filings are never resent).

## 3. Approval & Execution Order

### KEEP (Core Compliance Product — Owner-Confirmed)

- **Police filing & guest chasing:** `ubyport`, `validation`, `countries`, `statemachine`, `deadlines`, `watchdog`, `retention`, `headcount`, `guestcontract`, `web/guest` (minus Leon/OCR), `web/stays`, `web/staydetail`, `web/submissions`, `web/housebook`, `web/exports`, live RÚIAN (`ruian/suggest_live.go`, `okres.go`) + ARES, SES mail + reminders + duplicate-guest & double-booking alerts, manual UNL fallback.
- **Guest arrival:** TTLock (`ttlock`, `doorcodes`, permanent `cleaning_code` + `cleaning_property` PIN lifecycle), `apartmententrycode`, external guide URL (`guide_external_url` + `guide_published` + `guidemail`).
- **Stay fees & billing:** Full `stayfee*` + guest payment rails (Revolut/cash/QR) + PDFs, `platform_invoice` (`billing*`, `web/billing`), guest `web/invoices`.
- **Host ops, auth, analytics, AI & observability:** iCal sync (`ical`, `calendar`), dashboard + calendar, passkeys + magic links + TOTP, admin customers + impersonation (`web/customers`), public Czech SEO/calculators/signup/legal (`web/public`, `web/onboarding`, `ad_click` attribution kept while signup & Google Ads export use it), **Havel AI chat + surviving actions** (`web/ai/havel_*`, `aigateway`, `anthropic`, `actions`, `trustladder`), **PostHog** (`posthog`), core `internal/team`, `welcomeback`, `policyletter`, and **full Grafana Cloud monitoring (`alloy`, `cadvisor`, `node-exporter`, `obs`)**.

### Wave 0 — Unblock Staging, Recovery Docs & Pre-Flight (Approved First)

| Brief | Area | Notes |
|---|---|---|
| `2183` | **CI `go-layout-lint` aggregator** (`.github/workflows/ci.yml`) | Renames matrix job to `go-layout-lint-shard` and adds a `go-layout-lint` gate job (matching `go-test` + `go`) so `.github/workflows/deploy-lightsail.yml` unblocks staging & prod deploys. |
| `2184` | **Wave 0 recovery docs** (`README.md`, `docs/OPERATIONS.md`) | Replaces deleted Python/SQLite instructions in `README.md` with accurate Go-only stack/quickstart; documents image + `.env` pinning, add-only migration assumption, and post-restore UbyPort filing reconciliation in `docs/OPERATIONS.md`. |
| Owner step | **Archive, backup drill & staging rehearsal** | Create & protect `archive/v1-full-monolith`, pin current prod image + `.env` snapshot, run encrypted restore drill, deploy `main` to staging, rehearse rollback, and run the staging compliance acceptance path. |

### Wave 1 — Reversible, One-Release-at-a-Time Cuts (Approved Next)

| Step | Brief | Area | `.env` Change? | Rollback & Safety Notes |
|---|---|---|---|---|
| 1 | `2181` | **Archive Lifecycle Mail** (`go/internal/lifecyclemail`, mail-job `"lifecycle"` step) | None (`UBYHOST_LIFECYCLE_MAIL` already `0`) | Ship first (`Depends on: 2183`). Old `/mail/unsubscribe/{token}` links keep working (`web/public/unsub_token.go` is independent). |
| 2A | `2180` | **Meta CAPI Phase A — Drain & Unschedule** (delete `internal/metacapi`, unschedule `meta_capi`, keep no-op drain handler, update `ops.go`/`opspage`) | **None** | Fully reversible to previous image with unchanged `.env`; drains any open `meta_capi` rows to `done_at`; stops 1,009 weekly runs immediately. |
| 2 (owner) | Owner step | **Meta CAPI `.env` cut** | Remove `meta_capi` from `UBYHOST_GO_JOB_KINDS` & `UBYHOST_JOB_QUEUE_KINDS` | Run only after `2180` is live & soaked and `SELECT count(*) FROM job WHERE kind='meta_capi' AND done_at IS NULL AND dead_at IS NULL` is `0`. |
| 2B | `2185` | **Meta CAPI Phase B — Cleanup** (remove no-op `"meta_capi"` handler, interval, `jobs/queue.go` label, `UBYHOST_META_*` compose vars) | None | Reversible to `2180` (which already boots without `meta_capi` in `.env`). `ad_click` stays untouched. |
| 3A | `2182` | **Web Push Phase A — Drain, Unschedule & Remove Routes/UI** (delete `pushweb`/`pushsend`/`webpush`, unschedule `push`, keep no-op drain handler, remove `/account/push/*` & `/settings/phone` push UI, pin `UBYHOST_WEB_PUSH: "0"`, update `ops.go`/`opspage`) | **Keep `UBYHOST_WEB_PUSH=0`**; no job-kind edit | Stops 10,094 weekly runs immediately; fully reversible with unchanged `.env`; keeps PWA install card and all SES email alerts intact. |
| 3 (owner) | Owner step | **Web Push `.env` cut** | Remove `push` from `UBYHOST_GO_JOB_KINDS` & `UBYHOST_JOB_QUEUE_KINDS`; **keep `UBYHOST_WEB_PUSH=0`** | Run only after `2182` is live & soaked, 0 open `push` rows remain, and SES filing/cancellation/door-code email alerts are verified. |
| 3B | `2186` | **Web Push Phase B — Cleanup** (remove no-op `"push"` handler, `drainedJobKinds`, `jobs/queue.go` label, test fixtures) | Keep `UBYHOST_WEB_PUSH=0` | Reversible to `2182`. |
| 3C | `2187` *(to draft, Tier A)* | **Web Push Tier-A caller cleanup** (`ubyport.QueuePush` + `calendar`/`doorcodes` callers) | Remove `UBYHOST_WEB_PUSH=0` only after `2187` is live | Dedicated Tier A brief with explicit SES alert verification tests. |

### Waves 2–3 — Remaining Product Cuts (Gated on Pre-Cut Specs; Split for Haiku 5.5)

Do **not** draft or execute Wave 2–3 briefs until each cut clears its prerequisites and is split into <=30-tool-call Haiku 5.5 briefs:

- **Pre-cut gate 1 (Customer & copy reconciliation):** Before removing PMS, Leon, or OCR, reconcile pricing (`/cenik`), onboarding, help docs, customer entitlements, open obligations, and vendor commitments.
- **Pre-cut gate 2 (Havel contract):** Before `2187`/`2188` or cleaning cuts, define the exact surviving Havel tool & action list:
  - `havel_copilot_engine.go` currently registers `AgenticCopilotTools()` (`havel_copilot_leon_tools.go`), which imports `agentruntime`, `briefing`, and `intake` and exposes Leon/guide-card tools (`list_guest_questions`, `list_property_guide_cards`, `draft_guide_card_from_question`).
  - `havel_copilot_exec.go` executes `create_cleaning` and `dismiss_cleaning` against `cleaning_event`.
  - Specify how any pending `havel_action_proposal` rows referencing retired actions are handled cleanly (no crashes or stuck proposals).
- **Pre-cut gate 3 (Cleaning & PIN lifecycle):** Preserve the 1 active cleaner share and the `cleaning_property` (`code_id`, `pending_code_id`) + `cleaning_code` TTLock PIN lifecycle (`go/internal/doorcodes/cleaning/`, `go/internal/web/cleaning/host_codes.go`) until the host has verified any replacement.
- **Haiku 5.5 splitting rule:**
  - Retired Payments (`internal/payments`, `stripe_sweep`, ~5k LOC): 2-step job drain + 2 small briefs.
  - Passport Photos / OCR / `imgproc` (`photo_sweep`, ~2.3k LOC): 2-step job drain + 2 small briefs (after pricing/help reconciliation).
  - PMS / Channex / Booking / Inbox / Reviews (~22.5k LOC): split into 4–5 sequential briefs (unplug Havel & routes → `web/reviews` + `web/inbox` → `web/booking` → `web/pmsweb` + `web/pmscal` → `internal/pms`).
  - Leon AI & AI Guide Builder (`guide_import`, ~9.5k LOC): 2-step job drain + 3–4 small briefs (after Havel contract & copy reconciliation; keep `guide_external_url`).
  - Havel non-chat add-ons (`mcp`, `briefing`, `intake`, `webhooks`/`domain_outbox`, `agentruntime`, `exceptions`, ~5.5k LOC): 2–3 small briefs (after Havel contract).
  - Small verified dead extras (`palette`, `web/team` UI, offline `ruian/import.go`, ~1.6k LOC): 1–2 small briefs (keep live RÚIAN).
  - Cleaning simplification: only after Gate 3 sign-off.

### Separate Later Decisions (Not Approved for Execution Yet)

1. **Postgres schema drops (`00055` — BLOCKED):**
   - **Keep `ad_click`** while `go/internal/signup/register.go` (`DELETE FROM ad_click` on every signup) and `go/internal/signup/export.go` (Google Ads export) remain live.
   - Require a reviewed drop inventory listing every table, all Go callers (specifically including `go/internal/retention/workspace_delete.go`), FK/index/trigger dependencies, and legal retention obligations.
   - Update every surviving caller and pass full tests against the migrated schema before dropping any table.
   - Execute under a dedicated maintenance window (not normal blue/green `deploy.sh`) with a verified encrypted backup restore drill and a UbyPort post-restore filing reconciliation checklist.
2. **Hosting right-size (DEFERRED):** Measure peak RAM, blue/green deploy overlap RAM, restore performance, and true ancillary cost before leaving the current Lightsail plan (~$32–34/mo gross difference to Lightsail 2 GB is secondary to compliance stability).
3. **Full docs reset & Wave 7 UI refresh (DEFERRED):** Run only after the surviving feature set is settled and soaked in production.

## 4. Wave 0 — Owner Pre-Flight Steps (After `2183` & `2184` Merge)

1. Create and protect the archive snapshot:
   ```bash
   git fetch origin main
   git checkout main && git pull --ff-only origin main
   git tag -a archive/v1-full-monolith -m "Full UbyHost monolith snapshot before Jan 2027 simplification"
   git branch archive/v1-full-monolith
   git push origin archive/v1-full-monolith --tags
   ```
   Protect `archive/v1-full-monolith` in GitHub → Settings → Branches against deletion and force-push.
2. Record the live production image digest/SHA (`cat /opt/ubyhost/deploy/lightsail/.deployed-sha`) and save an encrypted off-host snapshot of `/opt/ubyhost/deploy/lightsail/.env` alongside a fresh `./scripts/backup.sh` run.
3. Verify the staging deploy workflow goes green on `main` (unblocked by `2183`), rehearse forward + backward rollback with matching `.env` on staging, and execute the staging compliance acceptance path before starting Wave 1.
