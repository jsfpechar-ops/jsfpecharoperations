# White-Label PMS, Unified Inbox & Leon AI Plan (NextPax-First, 2026-12-07)

**Status:** Technical plan — paused awaiting NextPax partner & sandbox response. No code written, no briefs issued yet, pricing/commercial packaging intentionally deferred until technical & partner gates close.
**Prior research:** [docs/HOSTEX.md](../HOSTEX.md) (Oct 2026 Hostex audit + §12 Channex/NoBeds/Beds24/NextPax market scan), [autopilot-agentic.md](autopilot-agentic.md) (Workstream H).

---

## 1. Product & Architectural Decisions (2026-12-07)

1. **Plan B — Full White-Label Unified App (Hostivio model):** End hosts live inside UbyHost for calendar/ARI, unified OTA inbox, reviews, smart locks, and Czech statutory compliance (`UbyPort`, domovní kniha, municipal stay fees). The connectivity engine stays hidden behind a provider-agnostic Go interface (`go/internal/pms/`). Core compliance plans (`Standard` / `Max`) remain clean and untouched; the PMS offering splits into its own tier/SKU later.
2. **Primary engine target — NextPax Supply API:** Headless white-label connectivity with programmatic per-customer accounts (`propertyManagerCode`), OTA contracting and existing-listing take-over, real-time ARI, unified Messaging API, Reviews API, and NAPI FIFO webhooks. **Hedge:** because every UI and workflow talks to `go/internal/pms/`, Channex or Hostex can plug in as a bridge adapter with zero UI rewrite if NextPax's `<50`-unit entry terms block day 1.
3. **Own AI engine — Leon Inbox (not HostGPT):** Hostex's HostGPT is capped at 10 replies/property/month (min 50/account) and is blind to Czech compliance. We run our own AI engine through `go/internal/aigateway/` + `go/internal/web/ai/` (`Leon`), giving full cost control, prompt caching, deterministic post-LLM validation (`LeonValidate`), and native UbyPort/check-in/door-code awareness.
4. **Native TTLock stays canonical:** Plan B defaults to UbyHost's native TTLock integration (`go/internal/ttlock/`) so PIN generation and check-in-gated reveal remain 100% inside UbyHost. External lock passthrough is used only when a host brings non-TTLock hardware via another adapter.
5. **Zero PCI scope:** Consistent with `UBYHOST_PAYMENTS_RETIRED`, Plan B relies on OTA-collected payouts (`payments_by_booking_enabled` on Booking.com; native payouts on Airbnb/Vrbo) and never stores raw guest card or VCC data.

---

## 2. UbyHost Guide + Leon vs. Hostex Guide + HostGPT (Audit & Upgrades to Build)

### Why UbyHost's Foundation Is Stronger
- **Structured card schema (`go/internal/web/ai/guide_data.go`):** 11 ordered topics (`arrival`, `wifi`, `heating`, `kitchen`, `rooms`, `bathroom`, `rules`, `trash`, `checkout`, `area`, `emergency`) with typed `Title`, `Location`, `Steps`, `WatchOut`, `Photos`, `VideoURL`, and `guide_fact` KV rows — far better LLM grounding than free-text knowledge blobs.
- **Deterministic safety (`leon_core.go`, `leon_prompt.txt`, `leon_prompt_access.txt`):** Strict JSON schema (`kind` enum `answer/ask_host/refuse/about_me/emergency/unclear`, `sources`, `host_summary`, `upset`), post-LLM `LeonValidate` checking cited card IDs and numbers/times against the card corpus, PII redaction (`LeonRedact`), and a hard access-code firewall.
- **Multi-provider gateway (`go/internal/aigateway/`):** Anthropic/OpenAI/Gemini adapters, failover, prompt caching, SSRF/DLP guards, and daily/monthly USD caps (`ai_usage`).

### 5 Hostex Ideas to Adopt Into UbyHost Guide + Leon
1. **Workspace-level default cards + property overrides:** Allow `guide_item.apartment_id IS NULL` for portfolio-wide policies (tone, house rules, pet/early-check-in rules, contact), merged beneath property cards before `LeonGuideBlock` renders (property card wins on conflict).
2. **Inline 1-tap "Save to Guide" ("Teach AI"):** When a host answers an `ask_host` thread in the Unified Inbox, offer a 1-tap chip that distills the answer via `aigateway` into a clean card update or custom card (`This flat` / `All flats`) with host confirmation.
3. **Curated FAQ memory (no raw-chat leakage):** Never feed uncurated historical conversations from other stays as facts (avoids repeating one-off freebies/exceptions). Store host-approved answers from "Save to Guide" as verified cards/facts; keep raw thread history scoped strictly to the current conversation.
4. **Clickable source chips (`c12`, `c15`):** `LeonSchema` already returns `sources`; render them as clickable chips under every inbox draft so the host can verify or edit the exact card in one click.
5. **Live non-PII `<stay_context>` block:** Inject `channel`, `check_in_date`, `check_out_date`, `nights`, `guest_count`, `checkin_form_status` + permanent guest check-in URL, `door_code_state` (never PIN digits), and `same_day_checkout_before` / `same_day_checkin_after` booleans (enriches `host_summary` on early/late requests while keeping `kind: "ask_host"`).

---

## 3. Verified NextPax Supply API Surface (Dec 2026)

| Area | Verified Capabilities & Limits |
|---|---|
| **Auth & Limits** | OAuth2 bearer (`api.nextpax.app/oauth/token`, sandbox `supply.sandbox.nextpax.app/oauth/token`); **100 req/s** global, **5 req/s** on `/oauth/token`. Singleflight token cache in Go. |
| **Partner Accounts** | Programmatic Accommodation Partner (`propertyManagerCode`) creation via API — 1 isolated code per UbyHost customer workspace. |
| **OTA Take-Over & Import** | `POST /channel-management/property/{propertyId}` supports `takeOverProperty` for **Airbnb (`AIR298`)**, **Booking.com (`BOO142`)**, **Vrbo (`HOM143`)**, **Expedia (`EXP270`)** with `"importContent": true, "importContentScope": ["fees-taxes", "rateplans"]` + future bookings (preserves reviews & ranking). Supports single-unit, multi-unit, unit-type mappings, and immutable property-level Airbnb Host ID. |
| **ARI & Pricing** | Real-time availability, rates, inventory, multiple rate plans, periodic + LOS rates, flat taxes & % fees. Airbnb `exclude_availability_data_from_los_records` fixes alteration price recalculation (requires sending pricing even for booked dates). |
| **Bookings API** | `GET /bookings`, `GET /bookings/{bookingId}` (`modifiedSince` incremental polling), reservation status updates/cancellations, raw OTA tax/fee breakdown (`channelSpecificInformation.priceDetails`). |
| **NAPI Webhooks** | FIFO webhooks for **Bookings** and **Messages**; Basic Auth or `X-API-Token`; validation handshake; auto-retry → temp deactivation → auto-reactivation; `200 OK` ack. Official best practice = **hybrid NAPI + 10–30 min `modifiedSince` polling**. |
| **Messaging API** | Shares Supply API credentials; `GET/POST /threads`, `GET/POST /messages`, `GET /messages/{threadId}`, `GET/POST /settings/{propertyManagerCode}` (API mode), attachments, scheduled messages across **Airbnb, Booking.com, Vrbo, Expedia**. |
| **Reviews & Promotions** | Reviews API (read + reply) and Promotions API across major OTAs. |
| **Tooling & Security** | Sandbox on `developer.nextpax.app`, official **NextPax Knowledge Base MCP** (Supply/Bookings/Messaging/NAPI specs, error meanings, certification journeys), EU entity (Netherlands), ISO/IEC 27001, PCI DSS. |

---

## 4. Target Technical Architecture (100% Go + PostgreSQL 17)

```mermaid
flowchart TB
    Host["Host / Manager (UbyHost Go Web + Turbo)"] --> UI["Calendar & ARI · Unified Inbox · OTA Take-Over · Compliance"]
    UI --> ACT["go/internal/actions (Tenant Scope · action_key · Audit · Outbox)"]
    UI --> LEON["Leon Inbox (go/internal/aigateway + Guide Defaults + Non-PII Stay Context)"]
    ACT --> PMS["go/internal/pms (Provider-Agnostic Adapter Interface)"]
    PMS --> NP["go/internal/pms/nextpax (OAuth2 Singleflight · Supply · Bookings · Messaging · NAPI)"]
    NP <--> API["NextPax Supply / Bookings / Messaging / NAPI"]
    API <--> OTAS["Airbnb · Booking.com · Vrbo · Expedia · GVR"]
    ACT --> UBY["go/internal/ubyport (Uby-WS SOAP + Doručenka Archive)"]
    ACT --> LOCK["go/internal/ttlock (Native Door Codes)"]
```

### Additive Goose Migrations (Next free migration: `00032`)
1. **`00032_pms_core.sql`:**
   - `pms_partner_account`: `owner_user_id`, `provider` (`nextpax`), `external_manager_code`, `status` (explicit state machine in `go/internal/statemachine/tables.go`), `messaging_mode`, `last_sync_at`, `last_error`.
   - `pms_property_mapping`: `apartment_id` ↔ `external_property_id`, `airbnb_host_id` (immutable once set), `unit_mode` (`single` | `multi_unit`), channel codes (`BOO142`, `AIR298`, `HOM143`, `EXP270`), take-over status.
   - `pms_webhook_event`: NAPI event dedupe + FIFO tracking (7-day purge in `go/internal/retention/`).
   - `reservation_channel_meta`: `reservation_id` ↔ `external_booking_id`, `channel_code`, `channel_booking_id`, `guest_country_iso`, `price_details_json` (non-PII financial breakdown).
2. **`00033_pms_ari.sql`:**
   - `property_rate_plan`: per-apartment rate plans (base rate, currency, cancellation policy, taxes/fees).
   - `property_calendar_day`: `(apartment_id, rate_plan_id, day)` → `available_units`, `price_minor`, `min_stay`, `max_stay`, `closed_to_arrival`, `closed_to_departure`, `sync_state` (`dirty` | `pushing` | `synced` | `error`).
3. **`00034_inbox_and_guide_defaults.sql`:**
   - `inbox_thread` & `inbox_message`: normalized channel threads linked to `reservation_id` + `apartment_id`; outbound message state machine (`draft` → `approved` → `sending` → `sent` | `uncertain_timeout` | `failed`).
   - `guide_item` workspace-default support (`apartment_id IS NULL`) with unique/index safety.

### Non-Negotiable Technical & Privacy Invariants
- **One-way PII firewall:** Inbound from NextPax = dates, property/channel IDs, nullable guest contact, country code, OTA message text. Outbound to NextPax = **zero passport numbers, ID scans, birthdates, nationalities, or UbyPort data**.
- **Never call NextPax inside a DB transaction.** ARI writes serialize via `domain_outbox` + per-property Postgres advisory lock so rapid edits never land out of order.
- **Idempotent ingestion & safe outbound messaging:** Inbound NAPI + `modifiedSince` polling route through `go/internal/actions` with deterministic `action_key`s. Outbound replies check remote thread history on timeout before any retry (never double-send).
- **Filing safety:** Unallocated multi-unit bookings raise `agent_exception` (`unallocated_unit`) and block auto-filing. Cancellations/date moves on already-`sent` UbyPort stays follow existing high-risk filing guardrails.
- **AI Trust Ladder for OTA Replies:**
  - *Level 1 (default):* Draft-first on every incoming message (`message_created`), with clickable source card chips, `upset`/`emergency` alerts, and 1-tap "Save to Guide".
  - *Level 2 (opt-in per property):* Auto-send only when `kind == "answer"`, `upset == false`, `LeonValidate` passes, no uncovered `host_summary`, and topic is on the safe allowlist (`wifi`, non-code `arrival`, `kitchen`, `heating`, `trash`, `checkout`, `area`). Commercial/refund/date/access-code/complaint/emergency messages always stop at host approval.
- **Certification observability:** Redacted structured request/response trace recorder in `go/internal/pms/nextpax` so sandbox certification logs can be exported cleanly without PII.

---

## 5. Phased Build Plan (Technical Gates Only)

| Phase | Scope | Exit Gate |
|---|---|---|
| **0. Sandbox, MCP & Schema Lock** | Connect NextPax sandbox + NextPax MCP. Verify: (1) `GET /bookings/{bookingId}` guest fields (`name`, `email`, `phone`, `country/nationality`) across Airbnb/Booking/Vrbo; (2) minimal fields for `POST /property-managers`, property creation, and `takeOverProperty` (`importContent`); (3) NAPI validation & payloads; (4) Messaging `bookingId` ↔ `threadId` & pre-booking inquiry behavior. Check in redacted golden fixtures. | Fixtures committed; sub-50-unit terms & GDPR DPA confirmed. |
| **1. Core PMS & Bookings Sync** | `go/internal/pms/` interface + `nextpax` client (OAuth2 singleflight, retries, cert trace recorder); migration `00032` + state machines; programmatic `propertyManagerCode` provisioning; `POST /webhooks/nextpax` (`200 OK` fast-ack + async worker) + 15-min `GET /bookings?modifiedSince=` poller routed into `go/internal/actions` + foreign-guest flagging + check-in link routing + `agent_exception`. | Sandbox booking → UbyHost stay → guest check-in → UbyPort mock Doručenka + native TTLock PIN; cross-tenant tests green. |
| **2. Unified Inbox + Leon AI** | Migration `00034`; NextPax Messaging API (`threads`/`messages` + NAPI + 15-min fallback); Guide workspace defaults + live non-PII `<stay_context>` + 1-tap "Save to Guide"; Hostivio-style Unified Inbox UI (`go/internal/web/inbox/`, light mode, Turbo) with compliance sidebar & clickable source chips; optional Level 2 safe auto-reply. | NextPax Messaging + NAPI certification passed; `LeonValidate` suite green; timeout-no-duplicate-send tests green; Playwright UX gate (390/768/1280). |
| **3. Calendar, ARI & OTA Take-Over** | Migration `00033`; outbox-serialized ARI worker (including Airbnb `exclude_availability_data_from_los_records`); multi-property Calendar & ARI editor (`go/internal/web/calendar/`) with UbyPort badges on booking bars; white-label OTA Take-Over wizard (`AIR298`, `BOO142`, `HOM143`, `EXP270`). | NextPax Supply API certification passed; live test property synced on Airbnb + Booking.com; Playwright UX gate green. |
| **4. Reviews, Privacy & Ops** | Reviews API sync (negative-review `agent_exception` + Morning Brief + Leon draft replies); `docs/privacy/ROPA.md`, `RETENTION.md`, `go/internal/retention/` updates + NextPax DPA; `/admin` partner & export health panel. | Retention & privacy tests green; lawyer-reviewed DPA/Terms live before wide launch. |

---

## 6. Pending Partner Outreach & Open Gates (Waiting on NextPax)

### Outreach Sent / Ready to Send (`support.api@nextpax.com` / `nextpax.com/channel-manager/supply-api`)
- **Asks:** (1) Sandbox credentials on `developer.nextpax.app` (Supply, Bookings, Messaging, Reviews, NAPI) + NextPax MCP access; (2) `<50`-unit entry pricing/ramp for initial 10–30 connected units; (3) confirmation of direct partner/reseller billing (zero NextPax branding or direct host contact); (4) EU GDPR DPA + Messaging API coverage for pre-booking inquiries and stay threads across Airbnb, Booking.com, and Vrbo.

### Open Decisions (Hold Until NextPax Replies)
1. **Engine go/no-go:** Proceed straight to Phase 0 on NextPax if `<50`-unit ramp terms fit; otherwise plug Channex or Hostex behind `go/internal/pms/` as an interim launch bridge.
2. **Commercial packaging & pricing:** Define SKU name (e.g., `UbyHost Ultra`), pricing ladder, annual onboarding-fee waiver, and dunning/seat-sync rules *after* Phase 0 closes.
3. **First executor briefs (`docs/tasks/2131-*` onward):** Drafted only after Phase 0 golden fixtures and NextPax certification checklist are locked.
   - `2131` — Phase 0 sandbox probe & golden fixtures (`go/internal/pms/nextpax/testdata/`)
   - `2132` — `00032_pms_core.sql` + state machines + `go/internal/pms/` interface & NextPax OAuth2 client
   - `2133` — NextPax Bookings hybrid sync (NAPI webhook + `modifiedSince` poller) wired into `go/internal/actions`
   - `2134` — `00034_inbox_and_guide_defaults.sql` + Leon Guide workspace defaults + `<stay_context>` + "Save to Guide"
   - `2135` — NextPax Messaging API + Unified Inbox UI (`go/internal/web/inbox/`) + UX gate
   - `2136` — `00033_pms_ari.sql` + outbox ARI worker + Calendar/ARI UI + OTA Take-Over wizard
   - `2137` — Reviews API, retention/ROPA updates & `/admin` PMS health panel
