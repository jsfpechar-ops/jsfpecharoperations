# White-Label PMS, Unified Inbox & Leon AI Plan (Full Hostex v3.21, 2026-12-08)

**Status:** Ready technical & UX plan — **Full Hostex Open API v3.21** is the sole PMS engine. Phase 0 starts immediately with a Hostex Pro trial token + OAuth/white-label email to `contact@hostex.io`. Pricing numbers stay deferred until Phase 0–1 validate live flows.
**Prior context:** [docs/HOSTEX.md](../HOSTEX.md) (Oct 2026 audit + setup SOP), [design-system.md](../design/design-system.md), [autopilot-agentic.md](autopilot-agentic.md) (Workstream H).

---

## 1. Locked Decisions (2026-12-08)

1. **Two products outside, one adaptive app inside:**
   - **Outside (marketing & pricing):** `ubyhost.com` + `/cenik` stays clean Czech compliance (`Standard` / `Max`); **`ubyhost.com/ultra`** is a dedicated landing page & SKU for the full PMS (`UbyHost Ultra`).
   - **Inside (`app.ubyhost.com`):** One Go binary, one shell (`go/internal/hostweb/layout/shell.html`), same login/passkeys/DB/guest links. One central capability resolver (`billing.Capabilities{HasPMS, HasInbox, HasARI, HasReviews}`) gates navigation and routes — `Standard`/`Max` users see **zero** PMS clutter or nag badges; `Ultra` users get a full Hostivio-class PMS workspace. Zero-migration upgrade from `Max` → `Ultra`.
2. **Full Hostex Open API v3.21 behind `go/internal/pms/`:**
   - Clean provider boundary (`go/internal/pms/` domain models + `go/internal/pms/hostex/` adapter) so Hostex quirks stay isolated from UI, `actions`, and Leon.
   - Start Phase 0–1 immediately with a Simple Access Token; upgrade to Hostex Partner OAuth 2.0 (`/oauth/authorizations`, `/oauth/revoke`) once approved.
3. **Own AI engine — Leon Inbox (not HostGPT):** HostGPT caps at 10 replies/property/month (min 50/account) and knows nothing about UbyPort. We run our own AI via `go/internal/aigateway/` + `go/internal/web/ai/` (`Leon`) with deterministic `LeonValidate`, prompt caching, model routing, and full compliance awareness.
4. **Native TTLock canonical:** Default to UbyHost's native TTLock (`go/internal/ttlock/`) so locks stay 100% inside UbyHost and PIN reveal gates on check-in completion, with optional reverse-passthrough via `PATCH /reservations/{stay_code}/check_in_details`. Hostex lock passthrough (`lock_mode = hostex`) is supported for non-TTLock hardware with the reservation-boundary drain rule.
5. **Zero PCI scope:** Consistent with `UBYHOST_PAYMENTS_RETIRED`, no card/payment processing inside UbyHost.

---

## 2. Account Provisioning, Reseller Billing & Cash-Flow Ops

`UbyHost Ultra` customers **never create, log into, or pay Hostex**. (`Max` hosts who already pay Hostex themselves can use an optional free "Connect your own Hostex" OAuth link.)

- **Isolated per-customer Hostex Pro account:** Before the 15-minute setup call, UbyHost ops creates one isolated account (`pms+<account_id>@ubyhost.com`), attaches UbyHost's company card (or consolidated partner invoice once agreed), and stores the Hostex login password in the **password manager only — never in Postgres**.
- **Single customer step (15-min setup call):** Host logs into their own Airbnb / Booking.com / Vrbo screen to authorize connectivity (`docs/HOSTEX.md §7`). Ops links listings, pastes the OpenAPI token (or runs OAuth), and confirms first stay sync.
- **Money flow:** Customer pays **one CZK invoice** to UbyHost (existing `platform_invoice` / `bank_payment`); UbyHost pays Hostex Pro in USD.
- **Cash-flow guardrails (mandatory):**
  1. **Match billing cadence:** Monthly `Ultra` customer → monthly Hostex Pro (zero sunk cost on churn). Prepaid annual `Ultra` customer → annual Hostex Pro (`$7/unit/mo`, waived onboarding fee).
  2. **7-day non-payment tripwire:** `go/internal/billingjob/` alerts ops 7 days before a delinquent monthly `Ultra` customer's Hostex renewal so ops pauses/hands over the seat before Hostex re-bills.
  3. **Seat count reconciliation:** Sync job compares `hostex_active_properties` against UbyHost's billed apartment count and flags/adjusts discrepancies automatically.
  4. **Clean exit:** On `Ultra` cancellation, remove UbyHost's card and hand over the isolated Hostex login (or disconnect channels) — host keeps all OTA listings and history.

---

## 3. UX & UI Blueprint (`docs/design/design-system.md` Compliant)

Wolt-calm light mode, sand neutrals, Manrope, **coral as a signal only** (one primary CTA, active nav, action badge), `12 px` minimum spacing, no fine print (help under `?`), zero horizontal scroll at `390 / 768 / 1280 px`. **Gate:** Approve light-mode HTML mockups (matching `mockup/ubyhost-redesign-v2.html` & `mockup/ubyhost-phone-v2.html`) before UI briefs `2136` and `2138` execute.

### Adaptive Navigation (`shell.html`)
- **Desktop Sidebar (`240 px`):**
  - `Standard`/`Max`: `Overview · Calendar · Stays · Properties · Cleaning · Stay fees` *(unchanged)*
  - `Ultra`: `Today · Inbox (badge) · Calendar (ARI) · Stays (+Reviews tab) · Properties (+Channels) · Cleaning · Stay fees`
- **Phone Bottom Tab Bar (`56 px`, Airbnb-minimal 5-slot):**
  - `Standard`/`Max`: `Today · Calendar · Stays · Properties · Menu` *(unchanged)*
  - `Ultra`: **`Today · Inbox · Calendar · Stays · Menu`** *(Properties, Cleaning, Fees, Reviews, Channels, Settings in Menu)*

### The 5 Signature `Ultra` Screens
1. **`Today` (`/`):** Max 4 quiet summary tiles (`Needs reply`, `Arriving today`, `Police due`, `Channel alerts` — no money metrics) + one unified *"What needs you"* action queue combining Leon escalations, Request-to-Book (`Approve`/`Decline`), unallocated multi-unit stays (`Assign flat`), and UbyPort deadlines.
2. **`Inbox` (`/inbox` — Hero Screen):**
   - *Desktop `1280 px+`:* 3-pane calm layout — Left thread list (`280 px`, filter tabs `Needs me / All / Inquiries / Reviews`, OTA icon + 1 status dot), Center chat + inline operational pills (`Booking confirmed`, `Check-in link sent`, `UbyPort Doručenka ✓`, `TTLock PIN ready`) + warm-sand **Leon Draft Card** (clickable source card chips `c04`/`c12`, single aligned row `[Send] [Edit] [⋮ Pre-approve / Special Offer / Note]`, 1-tap **"Save to Guide"** bar after manual host replies), Right Stay & Compliance Rail (`300 px`: 5-step Czech compliance card + `[Copy guest link]`). Collapses cleanly to 2-pane + slide-over drawer at `768–1024 px`.
   - *Phone `390 px`:* Stacked thread cards (`44 px` touch targets) → full-screen chat with top `[Stay · UbyPort ✓]` sheet trigger + 1-tap Leon Draft above composer.
3. **`Calendar` (`/calendar` — Interactive Multi-Channel ARI):**
   - *Desktop `1024 px+`:* Multi-property horizontal grid; booking bars carry channel mark + compliance status dot (`green/amber/coral`); open cells show nightly price + min-stay. Click/drag date range opens one `320 px` right-side `ui-section-card` edit panel (`Open/Block` master availability, `Nightly price`, `Min stay/CTA/CTD`, single coral `Save`, honest async state `Queued → Syncing → Synced ✓`).
   - *Phone `390 px`:* Airbnb-minimal vertical month grid per property (property switcher pill + tap dates → bottom sheet with single `Save`). Never a horizontal Gantt on phone.
4. **`Properties → Channels` & `Settings → Channels`:** Wolt-style `ui-kv` rows showing connected OTAs, sync health, lock mode (`Native TTLock` vs `Hostex passthrough`), canonical guest link (`UbyHost Guest Page`), and Leon Inbox mode + tone. Newly onboarded hosts see one clean *"Book 15-min channel setup call"* card.
5. **`Reviews` (sub-tab under `Stays` & `Inbox`):** `Needs reply` / `Published` list with Leon-drafted reply + single coral `[Post reply]`; ratings `< 4★` raise a `Today` action & Morning Brief alert.

---

## 4. Verified Hostex Open API v3.21 Surface

| Domain | Verified Hostex v3 Endpoints | Plan B Use |
|---|---|---|
| **Auth & Accounts** | `Hostex-Access-Token` (dev/manual); Partner OAuth 2.0 `/oauth/authorizations`, `/oauth/revoke`; `GET /channel_accounts`, `GET /listings` | Per-customer encrypted token vault |
| **Inventory** | `GET/POST /properties`, `/room_types`, `/groups`, `/tags` | 1:1 `apartment_id` ↔ `hostex_property_id` (IDUB-safe) |
| **Reservations** | `GET/POST/PATCH/DELETE /reservations`, `POST /reservations/{stay_code}/allocate`, `POST /reservations/{code}/approve`, `/decline`, `GET/PATCH /reservations/{stay_code}/guests`, `PUT /reservations/{stay_code}/stay_status` | Full lifecycle + fix `property_id=0` multi-unit allocation & Request-to-Book from UbyHost |
| **Check-In & Custom Fields** | `PATCH /reservations/{stay_code}/check_in_details`, `GET/PATCH /reservations/{stay_code}/custom_fields` | Push UbyHost guest link into `{{cf.*}}` shortcodes + reverse lock-code passthrough |
| **Calendar & ARI** | `GET/POST /availabilities` (property master — cascades to channels), `POST /listings/calendar`, `/listings/prices`, `/listings/inventories`, `/listings/restrictions` (**async**) | Unified Calendar & ARI editor |
| **Inbox & Deals** | `GET /conversations`, `GET/POST /conversations/{id}`, `POST /conversations/{id}/preapprovals`, `GET/POST/DELETE /conversations/{id}/special_offers`, `PATCH /conversations/{id}/note` | Unified Inbox + Airbnb pre-approvals & special offers |
| **Reviews & Promos** | `GET/POST /reviews/{reservation_code}`; Booking.com `/channel_accounts/booking/promotions` | Reviews feed + Leon draft replies |
| **Webhooks (Harsh)** | `GET/POST/PATCH/DELETE /webhooks` (`reservation_*`, `property_availability_updated`, `listing_calendar_updated`, `message_created`, `review_*`, `guest_review_created`, `authorization_revoked`) | **5s timeout, 3 retries, no replay, any HTTP status counts delivered, `410 Gone` auto-deletes OAuth webhooks** |

**What Hostex API cannot do:** OTA channel OAuth (15-min setup call), smart lock pairing (solved by native TTLock), Direct Booking builder / GVR / Owner Statements / Team Accounts (out of Plan B v1; Team Accounts use UbyHost `H1`). **Partner gate:** Written white-label confirmation from `contact@hostex.io` required before Phase 3 ARI write UI investment.

---

## 5. Leon Inbox AI Engine & 5 Guide Upgrades

Built on `go/internal/aigateway/` + `go/internal/web/ai/` (`guide_data.go`, `leon_core.go`, `LeonValidate`, `LeonRedact`, `leon_prompt_access.txt`):

1. **Workspace default cards (`guide_item.apartment_id IS NULL`):** Merged beneath property cards before `LeonGuideBlock` renders (property card wins on conflict).
2. **Inline 1-tap "Save to Guide" ("Teach AI"):** Distills a host's manual reply to an `ask_host` thread into a Guide card update/custom card (`This flat` / `All flats`) with host confirmation.
3. **Curated FAQ memory only:** Never feed uncurated past chats from other stays as facts (prevents repeating one-off freebies/exceptions).
4. **Clickable source chips + Host tone:** Render `LeonSchema.sources` (`c12`) under every draft; add per-workspace tone setting (Czech *vykání* vs *tykání*, formal vs friendly).
5. **Live non-PII `<stay_context>` + Trust Ladder:**
   - Inject `channel`, `check_in_date`, `check_out_date`, `nights`, `guest_count`, `checkin_form_status` + permanent guest URL, `door_code_state` (never PIN digits), and `same_day_checkout_before` / `same_day_checkin_after` booleans.
   - **Level 1 (default):** Draft-first on every `message_created` (routed via `aigateway` to a strong reasoning model such as `claude-sonnet-4-5`, `gpt-4.1-mini`, or `gemini-2.5-flash`).
   - **Level 2 (opt-in per property):** Auto-send only when `kind == "answer"`, `upset == false`, `LeonValidate` passes, a second lightweight verification call agrees, no uncovered `host_summary`, and topic is on the safe allowlist (`wifi`, non-code `arrival`, `kitchen`, `heating`, `trash`, `checkout`, `area`). Commercial/refund/date/access-code/complaint/emergency messages always stop at host approval.

---

## 6. Schema, Invariants & Ordered Brief List (Next Free: Task `2131`, Migration `00032`)

### Additive Goose Migrations
- **`00032_pms_core.sql`:** `pms_connection` (encrypted tokens/webhook secret, state machine `connected/revoked/error`), `pms_property_map` (`apartment_id` ↔ `external_property_id`, `lock_mode`, `messaging_owner`, `task_owner`, `listings_json`), `pms_webhook_dedupe` (ULID `event_id`, 7-day purge), `reservation_external_source` (`reservation_code`, `stay_code`, `channel_type`, `conversation_id`, `guest_country_iso`, `lock_code`, `lock_code_visible_after`).
- **`00033_pms_ari.sql`:** `pms_ari_push` async state machine (`queued` → `confirmed` | `stale_timeout`).
- **`00034_inbox_and_guide_defaults.sql`:** `inbox_thread`, `inbox_message` (`draft` → `approved` → `sending` → `sent` | `uncertain_timeout` | `failed`), `guide_item` workspace default support (`apartment_id IS NULL`) + workspace tone setting.

### Non-Negotiable Technical & Privacy Invariants
- **One-way PII firewall:** Zero passport numbers, ID scans, birthdates, nationalities, or UbyPort data ever leave UbyHost toward Hostex (outbound is strictly non-PII: permanent check-in URL via `custom_fields`, optional native PIN via `check_in_details`).
- **Harsh webhook receiver (`POST /webhooks/hostex/{conn_id}`):** Verify `Hostex-Webhook-Secret-Token` (no IP allowlist), ULID dedupe, enqueue async job, return **`200 OK` in `< 500 ms`**, **never return `410 Gone`**, permanent **6-hour reconciliation poller**, `authorization_revoked` → null tokens + critical `agent_exception`.
- **Non-idempotent outbound send (`POST /conversations/{id}`):** Never blind-retry on timeout; inspect `GET /conversations/{id}` first; enforce per-chat rate limits (`5/5s, 10/min, 30/30m, 60/2h, 120/day`).
- **All mutations through `go/internal/actions`** with tenant scope checks, `action_key` idempotency, audit logging, and cross-tenant 404 test suite. Never call Hostex inside a DB transaction.
- **Filing safety:** `property_id = 0` raises `unallocated_unit` (1-tap `allocate`); `guest_country_iso != 'CZ'` pre-flags foreign guests; cancellations/date moves on `sent` stays obey existing high-risk filing guardrails.

### Ordered Execution Briefs (Feature-Flagged: `UBYHOST_PMS_ENABLED`)
- **Track A — Foundation & Zero-Touch Sync:**
  - `2131` — Phase 0 trial probe & redacted Hostex v3.21 golden fixtures (`go/internal/pms/hostex/testdata/`)
  - `2132` — `billing.Capabilities` gate + `00032_pms_core.sql` + state machines + `go/internal/pms/` interface & Hostex v3 client
  - `2133` — 15-min polling sync (`pms_sync`) via `actions`, apartment mapping UI, `unallocated_unit` allocate flow, `custom_fields` link push & lock drain rule
  - `2134` — Harsh webhook receiver (`POST /webhooks/hostex/{conn_id}`) + 6h reconciliation + `authorization_revoked` + seat-count & 7-day renewal tripwire
- **Track B — Hero UX (Unified Inbox + Leon AI + `Today`):**
  - `2135` — Light-mode HTML UX mockups (`Ultra` Inbox & Calendar, desktop + 390px phone) for owner approval + `00034_inbox_and_guide_defaults.sql` + Leon Guide upgrades (workspace defaults, `<stay_context>`, tone, "Save to Guide", 2-model check)
  - `2136` — Adaptive `shell.html` nav (`Ultra` sidebar + phone tab bar) + Unified Inbox UI (`go/internal/web/inbox/`) + safe sender + Request-to-Book / pre-approvals / special offers + Playwright UX gate
  - `2137` — Unified `Today` command center (4 summary tiles + merged PMS/compliance action queue) + UX gate
- **Track C — Full PMS (Gated on Hostex Written White-Label OK):**
  - `2138` — `00033_pms_ari.sql` + Multi-Channel Calendar & ARI Editor (`go/internal/web/calendar/`, desktop timeline + 390px vertical month) + UX gate
  - `2139` — Reviews feed (`Needs reply` / `Published`) + Leon draft replies (`POST /reviews/{code}`) + `< 4★` Morning Brief alerts + UX gate
- **Track D — Scale & Public Product Split:**
  - `2140` — Hostex OAuth 2.0 self-serve (`/oauth/authorizations`, refresh rotation, `/oauth/revoke`), ROPA/Retention/DPA updates & `/admin` PMS health dashboard
  - `2141` — Public `ubyhost.com/ultra` landing page + `/cenik` quiet split + `ultra` billing plan & quote fixtures
