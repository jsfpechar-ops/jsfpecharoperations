# White-Label PMS, Unified Inbox & Leon AI Plan (Channex API v1, 2026-12-08)

**Status:** Active technical & UX plan — **Channex WhiteLabel API v1** is our `UbyHost Ultra` engine (Hostex rejected white-label/reseller/DPA; NextPax requires 50-unit minimum + contract before sandbox). Free Channex staging (`staging.channex.io`) lets us build and certify at `$0` before paying the `$130/mo` production platform fee.
**Prior context:** [docs/HOSTEX.md](../HOSTEX.md) (§12 Channex audit), [design-system.md](../design/design-system.md), [autopilot-agentic.md](autopilot-agentic.md) (Workstream H).

---

## 1. Locked Decisions (2026-12-08)

1. **Two products outside, one adaptive app inside:**
   - **Outside (marketing & pricing):** `ubyhost.com` + `/cenik` stays clean Czech compliance (`Standard` / `Max`); **`ubyhost.com/ultra`** is the dedicated landing page & SKU for the full PMS (`UbyHost Ultra`).
   - **Inside (`app.ubyhost.com`):** One Go binary, one shell (`go/internal/hostweb/layout/shell.html`), same login/passkeys/DB/guest links. One capability resolver (`billing.Capabilities{HasPMS, HasInbox, HasARI, HasReviews}`) gates navigation and routes — `Standard`/`Max` users see **zero** PMS clutter; `Ultra` users get a full Hostivio-class PMS workspace with zero-migration upgrades.
2. **Engine — Channex WhiteLabel API v1 behind `go/internal/pms/` (NextPax optional at 50+ units):**
   - **One UbyHost Channex account**, isolated customer `group_id` + `property_id` UUIDs created via API, single consolidated monthly USD invoice (`$130/mo` + `$0.50/unit` ARI + `$0.50/unit` Chat & Reviews = `$1/unit/mo`, zero unit minimum, EU-hosted DBs on AWS/DO EU, built-in Section 21 EU GDPR DPA).
   - **Clean scale path:** Because every UI, sync job, and AI workflow talks only to `go/internal/pms/`, **NextPax** can plug in as a second adapter once we cross 50+ units (for full OTA listing creation / content push / Vrbo messaging) with zero UI or Leon rewrite.
   - **Self-serve white-label onboarding:** Embed Channex's headless Channel iFrame (`app_mode=headless&redirect_to=/channels&property_id=...&channels=BDC,ABB,VRB`) inside UbyHost so hosts connect their existing Airbnb / Booking.com / Vrbo listings directly without manual account creation or mandatory setup calls.
   - **Optional `Max` BYO:** Hostex can stay as a lightweight future BYO Access-Token connector on `Max` (host pays Hostex directly; zero reseller billing or DPA liability).
3. **Own AI engine — Leon Inbox (`go/internal/aigateway/` + `go/internal/web/ai/`):** Full cost control, prompt caching, model routing, deterministic `LeonValidate`, and native UbyPort/check-in/door-code awareness.
4. **Native TTLock canonical:** Default to UbyHost's native TTLock (`go/internal/ttlock/`) so locks stay 100% inside UbyHost and PIN reveal gates cleanly on check-in completion.
5. **Zero PCI scope:** Consistent with `UBYHOST_PAYMENTS_RETIRED`, no card/VCC storage or Stripe tokenization inside UbyHost.

---

## 2. Verified Channex API v1 Surface & Certification Rules (Dec 2026)

| Domain | Verified Channex v1 Endpoints / Mechanism | Notes & Hard Requirements |
|---|---|---|
| **Auth & Hierarchy** | API Key (`user-api-key`) + one-time session tokens for Channel iFrame; `Group` (1 per UbyHost workspace) → `Property` (1 per apartment/IDUB) → `Room Type` → `Rate Plan` | All mapping UUIDs persisted in Postgres; single UbyHost master account |
| **Self-Serve Channel Onboarding** | Headless Channel iFrame (`/auth/exchange?oauth_session_key=...&app_mode=headless&redirect_to=/channels&property_id=...&channels=BDC,ABB,VRB`) | Hosts connect existing Airbnb, Booking.com, Vrbo listings under our UI; Channex does not create new OTA listings or push photos |
| **ARI Push (Rates & Availability)** | Separate batched Availability endpoint & Restrictions/Rates endpoint (FIFO per property) | **Hard certification rules:** event-driven (NOT DB polling), batched outbox queue respecting **`20 ARI/min`** rate limit, 429/5xx exponential backoff |
| **Bookings (Durable Feed)** | Global Webhook (`booking` / `booking_new` / `booking_modification` / `booking_cancellation` / `non_acked_booking`) + `GET /api/v1/booking_revisions/:id` + `POST .../ack` + fallback poll `GET /api/v1/booking_revisions/feed` | **Never use `GET /api/v1/bookings` for sync.** Must **ACK within 30 min** |
| **CRITICAL PII-Before-ACK Rule** | Since Nov 16, 2026, Channex masks guest `mail`, `phone`, `address`, `city`, `state`, `zip`, `country`, `notes`, and `raw_message` as `***` **immediately after ACK** | **Always extract & commit guest contact + `country` into UbyHost Postgres BEFORE calling `/ack`** |
| **Unified Messaging** | `GET /api/v1/message_threads`, `GET /api/v1/message_threads/:id`, `POST /api/v1/bookings/:booking_id/messages`, webhooks `message` & `message_thread_booking_assigned` | Covers **Booking.com, Airbnb (incl. pre-booking Inquiries without a booking!), and Expedia** (Vrbo messaging not yet supported) |
| **Reviews** | Reviews API + webhooks `review` & `updated_review` (category scores, `overall_score`, `booking_id`, reply support) | Covers Booking.com & Airbnb reviews |
| **Global Webhooks** | Single Global Webhook across all properties signed with **HMAC-SHA256** (zero-downtime secret rotation) + `property_id` in every payload | Verify HMAC on every request; ignore our own `user_id` on `ari` echo events |
| **Certification** | Free staging (`staging.channex.io`) + Booking.com test account / Booking CRS app + live screenshare verifying real outbox queue, retries, mapping, ARI batching, and revision ACK | Must run in main Go codebase, not a throwaway script |

---

## 3. UX & UI Blueprint (`docs/design/design-system.md` Compliant)

Wolt-calm light mode, sand neutrals, Manrope, **coral as a signal only** (one primary CTA, active nav, action badge), `12 px` minimum spacing, no fine print (help under `?`), zero horizontal scroll at `390 / 768 / 1280 px`. **Gate:** Owner approves light-mode HTML mockups (matching `mockup/ubyhost-redesign-v2.html` & `mockup/ubyhost-phone-v2.html`) before UI briefs `2136` and `2138` execute.

### Adaptive Navigation (`shell.html`)
- **Desktop Sidebar (`240 px`):**
  - `Standard`/`Max`: `Overview · Calendar · Stays · Properties · Cleaning · Stay fees` *(unchanged)*
  - `Ultra`: `Today · Inbox (badge) · Calendar (ARI) · Stays (+Reviews tab) · Properties (+Channels) · Cleaning · Stay fees`
- **Phone Bottom Tab Bar (`56 px`, Airbnb-minimal 5-slot):**
  - `Standard`/`Max`: `Today · Calendar · Stays · Properties · Menu` *(unchanged)*
  - `Ultra`: **`Today · Inbox · Calendar · Stays · Menu`** *(Properties, Cleaning, Fees, Reviews, Channels, Settings in Menu)*

### The 5 Signature `Ultra` Screens
1. **`Today` (`/`):** Max 4 quiet summary tiles (`Needs reply`, `Arriving today`, `Police due`, `Channel alerts` — no money metrics) + one unified *"What needs you"* queue merging Leon escalations, Airbnb inquiries, unacknowledged/sync alerts, and UbyPort deadlines.
2. **`Inbox` (`/inbox` — Hero Screen):**
   - *Desktop `1280 px+`:* 3-pane calm layout — Left thread list (`280 px`, filter tabs `Needs me / All / Inquiries / Reviews`, OTA icon + 1 status dot), Center chat + inline operational pills (`Booking confirmed`, `Check-in link sent`, `UbyPort Doručenka ✓`, `TTLock PIN ready`) + warm-sand **Leon Draft Card** (clickable source card chips `c04`/`c12`, single aligned row `[Send] [Edit] [⋮ Regenerate / Copy guest link]`, 1-tap **"Save to Guide"** bar after manual host replies), Right Stay & Compliance Rail (`300 px`: 5-step Czech compliance card). Collapses cleanly to 2-pane + drawer at `768–1024 px`.
   - *Phone `390 px`:* Stacked thread cards (`44 px` targets) → full-screen chat with top `[Stay · UbyPort ✓]` sheet trigger + 1-tap Leon Draft above composer.
3. **`Calendar` (`/calendar` — Canonical ARI Editor):**
   - *Desktop `1024 px+`:* Multi-property horizontal grid; booking bars carry channel mark + compliance status dot (`green/amber/coral`); open cells show nightly price + min-stay. Click/drag date range opens one `320 px` right-side `ui-section-card` panel (`Open/Block`, `Nightly price`, `Min stay / CTA / CTD / Stop sell`, single coral `Save`, honest outbox badge `Queued → Synced ✓`).
   - *Phone `390 px`:* Airbnb-minimal vertical month grid per property (property switcher pill + tap dates → bottom sheet with single `Save`). Never a horizontal Gantt on phone.
4. **`Properties → Channels`:** Embedded Channex headless Channel iFrame (connect/map Airbnb, Booking.com, Vrbo self-serve) + Wolt-style `ui-kv` rows for sync health, native TTLock, canonical UbyHost Guest Page link, and Leon Inbox mode + tone.
5. **`Reviews` (sub-tab under `Stays` & `Inbox`):** `Needs reply` / `Published` list with category scores, Leon-drafted reply + single coral `[Post reply]`; ratings `< 4★` (or `< 8/10` on Booking.com) raise a `Today` action & Morning Brief alert.

---

## 4. Leon Inbox AI Engine & 5 Guide Upgrades

Built on `go/internal/aigateway/` + `go/internal/web/ai/` (`guide_data.go`, `leon_core.go`, `LeonValidate`, `LeonRedact`, `leon_prompt_access.txt`):

1. **Workspace default cards (`guide_item.apartment_id IS NULL`):** Merged beneath property cards before `LeonGuideBlock` renders (property card wins on conflict).
2. **Inline 1-tap "Save to Guide" ("Teach AI"):** Distills a host's manual reply to an `ask_host` thread into a Guide card update/custom card (`This flat` / `All flats`) with host confirmation.
3. **Curated FAQ memory only:** Never feed uncurated past chats from other stays as facts (prevents repeating one-off freebies/exceptions).
4. **Clickable source chips + Host tone:** Render `LeonSchema.sources` (`c12`) under every draft; add per-workspace tone setting (Czech *vykání* vs *tykání*, formal vs friendly).
5. **Live non-PII `<stay_context>` + Trust Ladder:**
   - Inject `channel`, `check_in_date`, `check_out_date`, `nights`, `guest_count`, `checkin_form_status` + permanent guest URL, `door_code_state` (never PIN digits), and `same_day_checkout_before` / `same_day_checkin_after` booleans.
   - **Level 1 (default):** Draft-first on every incoming `message` webhook (routed via `aigateway` to a strong reasoning model such as `claude-sonnet-4-5`, `gpt-4.1-mini`, or `gemini-2.5-flash`).
   - **Level 2 (opt-in per property):** Auto-send only when `kind == "answer"`, `upset == false`, `LeonValidate` passes, a second lightweight verification call agrees, no uncovered `host_summary`, and topic is on the safe allowlist (`wifi`, non-code `arrival`, `kitchen`, `heating`, `trash`, `checkout`, `area`). Commercial/refund/date/access-code/complaint/emergency messages always stop at host approval.

---

## 5. Schema, Invariants & Ordered Brief List (Next Free: Task `2131`, Migration `00032`)

### Additive Goose Migrations
- **`00032_pms_core.sql`:** `pms_workspace` (`owner_user_id` → Channex `group_id`), `pms_property_map` (`apartment_id` ↔ Channex `property_id`, `room_type_id`, `rate_plan_id`, `chat_enabled`, `status` state machine in `go/internal/statemachine/tables.go`), `pms_revision_log` (`revision_id` UUID PK, `booking_id`, `acked_at`, 30-day purge), `reservation_external_source` (`reservation_id` ↔ Channex `booking_id`, `ota_name`, `ota_reservation_code`, `guest_country_iso`, `message_thread_id`).
- **`00033_pms_ari.sql`:** `property_rate_plan`, `property_calendar_day` (`apartment_id, rate_plan_id, day` → `availability, price_minor, min_stay, max_stay, cta, ctd, stop_sell`), and `pms_ari_outbox` (FIFO batched queue respecting `20 ARI/min` + 429/5xx exponential backoff).
- **`00034_inbox_and_guide_defaults.sql`:** `inbox_thread` (supports pre-booking Airbnb inquiries where `reservation_id IS NULL`, linked automatically on `message_thread_booking_assigned`), `inbox_message` (`draft` → `approved` → `sending` → `sent` | `failed`), `guide_item` workspace default support (`apartment_id IS NULL`) + workspace tone setting.

### Non-Negotiable Technical & Privacy Invariants
- **Extract & persist PII BEFORE `/ack`:** Never acknowledge a Channex booking revision until guest `mail`, `phone`, `country`, and stay rows are durably committed in Postgres (Channex masks fields to `***` immediately after ACK).
- **One-way PII firewall:** Zero passport numbers, ID scans, birthdates, nationalities, or UbyPort data ever leave UbyHost toward Channex.
- **Event-driven batched ARI outbox:** Every calendar/booking availability change enqueues into `pms_ari_outbox` immediately (never DB polling), batches availability separately from rates/restrictions, enforces `<= 20 ARI/min` per property, and retries 429/5xx with backoff (required for Channex certification).
- **Global Webhook security:** `POST /webhooks/channex` verifies HMAC-SHA256 signature, enqueues async processing, returns `200 OK` fast; fallback poll on `GET /api/v1/booking_revisions/feed` every 10 min guarantees zero missed bookings even during outages.
- **All mutations through `go/internal/actions`** with tenant scope checks, `action_key` idempotency, audit logging, and cross-tenant 404 tests. Never call Channex inside a DB transaction.
- **Filing safety:** `guest_country_iso != 'CZ'` pre-flags foreign guests before check-in opens; cancellations/date moves on `sent` UbyPort stays obey existing high-risk filing guardrails.

### Ordered Execution Briefs (Feature-Flagged: `UBYHOST_PMS_ENABLED`, `$0` Staging Build First)
- **Track A — Foundation, ARI Outbox & Booking Revisions (Certification Core):**
  - `2131` — Channex staging account setup (`staging.channex.io`), golden JSON fixtures (`booking_revisions`, `message_threads`, `reviews`, `ari` payloads) & `go/internal/pms/` interface + Channex v1 client
  - `2132` — `billing.Capabilities` gate + `00032_pms_core.sql` + `00033_pms_ari.sql` + state machines + Channex `Group`/`Property`/`Room Type`/`Rate Plan` provisioning
  - `2133` — Event-driven batched ARI outbox worker (`20 ARI/min`, 429/5xx backoff) + Global HMAC webhook (`POST /webhooks/channex`) + PII-before-ACK `booking_revisions` ingestion & 10-min `/feed` fallback wired into `go/internal/actions`
  - `2134` — Self-serve headless **Channel iFrame** inside `Properties → Channels` + Channex PMS Certification dry-run on Booking.com test account / Booking CRS
- **Track B — Hero UX (Unified Inbox + Leon AI + `Today`):**
  - `2135` — Light-mode HTML UX mockups (`Ultra` Inbox & Calendar, desktop + 390px phone) for owner approval + `00034_inbox_and_guide_defaults.sql` + Leon Guide upgrades (workspace defaults, `<stay_context>`, tone, "Save to Guide", 2-model check)
  - `2136` — Adaptive `shell.html` nav (`Ultra` sidebar + phone tab bar) + Unified Inbox UI (`go/internal/web/inbox/`, incl. Airbnb inquiries & `message_thread_booking_assigned`) + Playwright UX gate
  - `2137` — Unified `Today` command center (4 summary tiles + merged PMS/compliance action queue) + UX gate
- **Track C — Calendar ARI UI, Reviews & Public Launch:**
  - `2138` — Multi-Channel Calendar & ARI Editor (`go/internal/web/calendar/`, desktop timeline + 390px vertical month) + UX gate
  - `2139` — Reviews feed (`Needs reply` / `Published`) + Leon draft replies + low-rating Morning Brief alerts + UX gate
  - `2140` — Channex live certification screenshare, ROPA/Retention updates (Channex Section 21 EU DPA), `/admin` PMS health & billing seat reconciliation
  - `2141` — Public `ubyhost.com/ultra` landing page + `/cenik` quiet split + `ultra` billing plan & quote fixtures
