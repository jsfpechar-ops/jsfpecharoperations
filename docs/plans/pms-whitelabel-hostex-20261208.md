# White-Label PMS, Unified Inbox & Leon AI Plan (Full Hostex v3.21, 2026-12-08)

**Status:** Active technical plan — pivoted from NextPax (requires 50-unit minimum + signed contract before sandbox) to **Full Hostex Open API v3.21** for launch (units 1–50). Pricing/commercial packaging remains deferred until Phase 0–1 validate live flows.
**Prior context:** [docs/HOSTEX.md](../HOSTEX.md) (Oct 2026 audit + partnership email drafts), [autopilot-agentic.md](autopilot-agentic.md) (Workstream H).

---

## 1. Locked Owner & CTO Decisions (2026-12-08)

1. **Plan B — Full White-Label Unified App (Hostivio model):** Hosts operate inside UbyHost for calendar/ARI, unified OTA inbox, Request-to-Book / pre-approvals / special offers, reviews, smart locks, and Czech compliance (`UbyPort`, domovní kniha, municipal stay fees). Core compliance plans (`Standard` / `Max`) stay clean and untouched; the PMS offering splits into its own SKU later.
2. **Launch engine — Full Hostex (Open API v3.21) behind a provider-agnostic Go interface (`go/internal/pms/`):**
   - Start immediately with a Simple Access Token (zero upfront unit floor), graduate to Hostex OAuth 2.0 (`/oauth/authorizations`, `/oauth/revoke`) for self-serve & managed multi-account scale.
   - **Per-customer isolated Hostex accounts** (never one shared master account — GDPR isolation, clean customer exit/handover, independent 1,200 req/min rate limits). Hidden-account login passwords stay in the password manager only, never in Postgres.
   - **50-unit scale hedge:** Every UI, sync job, and AI workflow talks only to `go/internal/pms/`. Crossing 50+ units lets us plug **NextPax** or **Channex** underneath with zero UI or Leon rewrite.
3. **Own AI engine — Leon Inbox (not HostGPT):** HostGPT is capped at 10 replies/property/month (min 50/account) and is blind to Czech compliance. We run our own AI via `go/internal/aigateway/` + `go/internal/web/ai/` (`Leon`) with deterministic `LeonValidate`, prompt caching, model routing, and native UbyPort/check-in/door-code awareness.
4. **Native TTLock canonical:** Default to UbyHost's native TTLock (`go/internal/ttlock/`) so locks stay 100% inside UbyHost UI and PIN reveal gates cleanly on check-in completion, with optional reverse-passthrough via `PATCH /reservations/{stay_code}/check_in_details`. Hostex lock passthrough (`lock_mode = hostex`) is supported when a host brings non-TTLock hardware (enforcing the reservation-boundary drain rule on mode switch).
5. **Zero PCI scope:** Consistent with `UBYHOST_PAYMENTS_RETIRED`, no card/payment processing inside UbyHost.

---

## 2. Verified Hostex Open API v3.21 Surface (Dec 2026)

Hostex expanded its Open API significantly through v3.21.0 — covering almost the entire Plan B PMS surface via API:

| Domain | Verified Hostex v3 Endpoints | Plan B Use |
|---|---|---|
| **Auth & Accounts** | `Hostex-Access-Token` (dev/manual); Partner OAuth 2.0 `/oauth/authorizations`, `/oauth/revoke`; `GET /channel_accounts`, `GET /listings` | Per-customer isolated token vault (AES-256-GCM / Fernet encrypted) |
| **Inventory & Mapping** | `GET/POST /properties`, `GET/POST /room_types`, `GET/POST/PATCH/DELETE /groups`, `/tags` | 1:1 `apartment_id` ↔ `hostex_property_id` (IDUB-safe mapping) |
| **Reservations & Multi-Unit** | `GET/POST/PATCH/DELETE /reservations`, `POST /reservations/{stay_code}/allocate`, `POST /reservations/{code}/approve`, `/decline`, `GET/PATCH /reservations/{stay_code}/guests`, `PUT /reservations/{stay_code}/stay_status` | Full stay lifecycle + fix `property_id=0` multi-unit allocation & Request-to-Book directly from UbyHost |
| **Check-In & Custom Fields** | `PATCH /reservations/{stay_code}/check_in_details`, `GET/PATCH /reservations/{stay_code}/custom_fields` | Push UbyHost guest check-in URL into `{{cf.*}}` shortcodes + reverse lock-code passthrough |
| **Calendar & ARI** | `GET/POST /availabilities` (property master calendar — cascades to channels), `POST /listings/calendar`, `POST /listings/prices`, `/listings/inventories`, `/listings/restrictions` (all **async**) | Unified Calendar + price/min-stay/block editor (separate master vs per-channel inventory!) |
| **Unified Inbox & Deals** | `GET /conversations`, `GET/POST /conversations/{id}`, `POST /conversations/{id}/preapprovals`, `GET/POST/DELETE /conversations/{id}/special_offers`, `PATCH /conversations/{id}/note` | Hostivio-style Unified Inbox + Airbnb inquiry pre-approvals & special offers |
| **Reviews & Promotions** | `GET /reviews`, `POST /reviews/{reservation_code}`; Booking.com `GET/POST/PATCH /channel_accounts/booking/promotions` (+ activate/deactivate/excluded_dates) | Reviews feed + Leon draft replies + Booking.com promo controls |
| **Optional Extras** | `GET/POST/PATCH/DELETE /tasks`, `/staffs`, `/transactions`, `/knowledge_bases`, `/calendar_share_links`, `/automation/actions` | Available later (keep UbyHost `cleaning/` vs Hostex `/tasks` strictly one-owner per workspace) |
| **Webhooks (Harsh)** | `GET/POST/PATCH/DELETE /webhooks` — events: `reservation_created/updated`, `property_availability_updated`, `listing_calendar_updated`, `message_created`, `review_created/updated`, `guest_review_created`, `authorization_revoked` | **5s timeout, 3 retries, no replay, any HTTP code counts delivered, `410 Gone` auto-deletes OAuth webhooks** |

### What Hostex API Still Cannot Do (Honest Boundaries)
1. **OTA channel authorization:** Connecting Airbnb / Booking.com / Vrbo still happens in the channel's own screen (10–15 min assisted onboarding call per host; SOP in `docs/HOSTEX.md §7`).
2. **Smart lock pairing:** No lock CRUD API — solved by keeping UbyHost's native TTLock canonical.
3. **Direct Booking Site builder / GVR / Owner Statements / Team Accounts:** No API endpoints; not part of hidden Plan B v1 (Team Accounts build on UbyHost `H1` when needed).
4. **White-label permission gate:** Written confirmation from Hostex (`contact@hostex.io`, `docs/HOSTEX.md §8`) is required before investing heavily in ARI write UI (Phase 3).

---

## 3. Leon Inbox AI Engine & 5 Guide Upgrades (Beating HostGPT)

UbyHost's existing `guide_item` + `Leon` (`go/internal/web/ai/`) + `go/internal/aigateway/` already beat HostGPT on structured grounding, deterministic post-LLM verification (`LeonValidate`), PII redaction (`LeonRedact`), access-code firewall (`leon_prompt_access.txt`), and zero reply caps. To match/beat HostGPT & HostBuddy in the OTA inbox, we add:

1. **Workspace-level default cards (`guide_item.apartment_id IS NULL`):** Portfolio-wide defaults merged beneath property cards before `LeonGuideBlock` renders (property card wins on conflict).
2. **Inline 1-tap "Save to Guide" ("Teach AI"):** When a host answers an `ask_host` thread in UbyHost Inbox, 1-tap distills the answer via `aigateway` into a clean card update/new card (`This flat` / `All flats`) with host confirmation.
3. **Curated FAQ memory (no raw-chat leakage):** Never feed uncurated historical chats from other stays as facts (prevents repeating one-off exceptions). Only host-approved Guide cards/facts become reusable knowledge.
4. **Clickable source chips + Host tone setting:** Render `LeonSchema.sources` (`c12`, `c15`) as clickable chips under every draft; add per-workspace tone preference (e.g., Czech *vykání* vs *tykání*, formal vs friendly).
5. **Live non-PII `<stay_context>` + 2-model check for Level 2 autopilot:**
   - Inject `channel`, `check_in_date`, `check_out_date`, `nights`, `guest_count`, `checkin_form_status` + permanent guest check-in URL, `door_code_state` (never PIN digits), and `same_day_checkout_before` / `same_day_checkin_after` booleans.
   - **Level 1 (default):** Draft-first on every `message_created` (using a strong reasoning model via `aigateway`, e.g., `claude-sonnet-4-5` / `gpt-4.1-mini` / `gemini-2.5-flash`).
   - **Level 2 (opt-in per property):** Auto-send only when `kind == "answer"`, `upset == false`, `LeonValidate` passes, second lightweight verification call agrees, no uncovered `host_summary`, and topic is on the safe allowlist (`wifi`, non-code `arrival`, `kitchen`, `heating`, `trash`, `checkout`, `area`). Commercial/refund/date/access-code/complaint/emergency messages always stop at host approval.

---

## 4. Target Go + PostgreSQL 17 Architecture & Migrations

### Additive Goose Migrations (Next free migration: `00032`)
1. **`00032_pms_core.sql`:**
   - `pms_connection`: `owner_user_id`, `provider` (`hostex`), `external_account_id`, `auth_mode` (`token` | `oauth`), encrypted access/refresh tokens + `token_expires_at`, `webhook_id`, encrypted `webhook_secret`, `status` (explicit state machine in `go/internal/statemachine/tables.go`: `connected`, `revoked`, `error`), `last_sync_at`, `last_error`.
   - `pms_property_map`: `apartment_id` ↔ `external_property_id`, `external_room_type_id`, `lock_mode` (`native` | `hostex`), `messaging_owner` (`ubyhost` | `hostex`), `task_owner` (`ubyhost` | `hostex`), linked OTA `listings_json`, `last_synced_at`.
   - `pms_webhook_dedupe`: `event_id` (ULID PK), `received_at` (7-day purge in `go/internal/retention/`).
   - `reservation_external_source`: `reservation_id` ↔ `external_provider`, `reservation_code`, `stay_code`, `channel_type`, `channel_id`, `conversation_id`, `guest_country_iso`, `lock_code`, `lock_code_visible_after`.
2. **`00033_pms_ari.sql`:**
   - `pms_ari_push`: async push tracker (`queued` → `confirmed` | `stale_timeout`) for `POST /availabilities`, `/listings/prices`, `/listings/inventories`, `/listings/restrictions`, reconciled via `listing_calendar_updated` / `property_availability_updated` webhooks and read-back verification.
3. **`00034_inbox_and_guide_defaults.sql`:**
   - `inbox_thread` & `inbox_message`: synced Hostex conversations linked to `reservation_id` + `apartment_id`; outbound state machine (`draft` → `approved` → `sending` → `sent` | `uncertain_timeout` | `failed`).
   - `guide_item` workspace-default support (`apartment_id IS NULL`) + workspace tone setting.

### Non-Negotiable Technical & Privacy Invariants
- **Harsh webhook receiver (`POST /webhooks/hostex/{conn_id}`):** Verify `Hostex-Webhook-Secret-Token` (no IP allowlist), insert ULID `event_id` into `pms_webhook_dedupe`, enqueue async Postgres job, return **`200 OK` in `< 500 ms`**. **Never return `410 Gone`** on transient errors. On `authorization_revoked`: null tokens, set `status = revoked`, raise critical `agent_exception` (`pms_disconnected`). Keep a **6-hour reconciliation poller** permanently.
- **Non-idempotent outbound messaging (`POST /conversations/{id}`):** Returns no message ID and is not idempotent. On timeout/5xx, **never blind-retry** — fetch `GET /conversations/{id}`, inspect recent messages/timestamp, and only retry or alert host if confirmed absent. Respect per-chat limits (`5/5s, 10/min, 30/30m, 60/2h, 120/day`).
- **One-way PII firewall:** Inbound = dates, property/channel IDs, nullable guest contact, ISO country code, OTA messages, `lock_code`. Outbound to Hostex = **zero passport numbers, ID scans, birthdates, nationalities, or UbyPort data** (only permanent guest check-in URL via `custom_fields` and optional native PIN via `check_in_details`).
- **Filing & multi-unit safety:** `property_id = 0` stays never attach to a random IDUB — they raise `unallocated_unit` in `agent_exception` with a 1-tap allocate flow calling `POST /reservations/{stay_code}/allocate`. `guest_country_iso != 'CZ'` pre-flags foreign guests before check-in opens. Cancellations/date moves on already-`sent` UbyPort stays obey existing high-risk filing guardrails.
- **Never call Hostex inside a DB transaction.**

---

## 5. Phased Build Plan & Brief Outline (Next Free Task: `2131`)

| Phase | Scope | Exit Gate |
|---|---|---|
| **0. Trial Token & Partner Gate** | Create 1 Hostex Pro trial account + Simple Access Token; send OAuth + white-label permission + DPA email to `contact@hostex.io` (`docs/HOSTEX.md §8 & §10`); capture real v3.21 JSON fixtures (`reservations`, `conversations`, `listings/calendar`, `reviews`, `custom_fields`). | Real golden fixtures committed; OAuth & white-label request in flight. |
| **1. Core PMS Adapter & Polling Sync** | `00032_pms_core.sql` + state machines; `go/internal/pms/` interface + `hostex` client; 15-min reservations poller wired into `go/internal/actions` (`action_key` idempotency); apartment mapping UI; `unallocated_unit` exception + `allocate` action; `custom_fields` check-in link push; native TTLock / lock-passthrough drain rule. | End-to-end Hostex trial booking → UbyHost stay → guest check-in → UbyPort mock Doručenka + door code; cross-tenant tests green. |
| **2. Webhooks, Unified Inbox & Leon AI** | `POST /webhooks/hostex/{conn_id}` (`<500ms` ack, ULID dedupe, 6h reconciliation); `00034_inbox_and_guide_defaults.sql`; Hostivio-style Unified Inbox (`go/internal/web/inbox/`, light mode, Turbo) with compliance sidebar, pre-approvals/special offers, and Request-to-Book approve/decline; Leon Inbox auto-drafts + clickable source chips + 1-tap "Save to Guide" + optional Level 2 auto-reply. | Timeout-no-duplicate-send tests green; `LeonValidate` suite green; cross-tenant isolation green; Playwright UX gate (390/768/1280). |
| **3. Calendar, ARI Write UI & Reviews** | *(Gated on Hostex written white-label confirmation)* `00033_pms_ari.sql`; unified Calendar UI (`go/internal/web/calendar/`) with UbyPort filing badges; master availability (`POST /availabilities`) vs per-channel prices/restrictions (`POST /listings/prices`, `/restrictions`) via async `pms_ari_push` state machine; Reviews feed + Leon draft replies (`POST /reviews/{code}`). | Live price/block round-trip confirmed on test listing; Playwright UX gate green. |
| **4. OAuth Self-Serve, Privacy & Ops** | Hostex OAuth 2.0 (`/oauth/authorizations`, refresh rotation, `/oauth/revoke`, `authorization_revoked`); `docs/privacy/ROPA.md`, `RETENTION.md`, `go/internal/retention/` + Hostex DPA; `/admin` PMS health dashboard. | Retention/privacy tests green; lawyer-approved DPA/Terms live before wide launch. |

### Ordered Brief List (Ready to Issue After Phase 0 Fixtures Land)
1. `2131` — Phase 0 live trial probe & redacted v3.21 golden fixtures (`go/internal/pms/hostex/testdata/`)
2. `2132` — `00032_pms_core.sql` + state machines + `go/internal/pms/` interface & Hostex v3 HTTP client
3. `2133` — Hostex polling sync (`pms_sync`) into `go/internal/actions`, apartment mapping UI, `unallocated_unit` allocate flow & lock drain rule
4. `2134` — Harsh webhook receiver (`POST /webhooks/hostex/{conn_id}`) + 6h reconciliation + `authorization_revoked` handling
5. `2135` — `00034_inbox_and_guide_defaults.sql` + Leon Guide workspace defaults + `<stay_context>` + tone + "Save to Guide"
6. `2136` — Unified Inbox UI (`go/internal/web/inbox/`) + safe non-idempotent sender + pre-approvals/special offers/approve-decline + UX gate
7. `2137` — `00033_pms_ari.sql` + Calendar/ARI editor (`go/internal/web/calendar/`) + Reviews feed + UX gate *(after Hostex white-label OK)*
8. `2138` — Hostex OAuth 2.0 self-serve, retention/ROPA updates & `/admin` PMS health panel
