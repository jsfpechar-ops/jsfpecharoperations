# Records of processing (Article 30 GDPR)

**Status:** input for counsel. It records what the code actually does; a
qualified Czech/EU data-protection lawyer should confirm the lawful bases and
the retention periods before it is relied on. Companion: `RETENTION.md` (LD-3),
`INCIDENT_RESPONSE.md` (LD-5), `docs/vendors/README.md` (LD-9).

## A. Processor record — guest data (Art 30(2))

UbyHost is a **processor** for the guest data that each accommodation provider
(the **controller**) collects. The controller is the provider's operating legal
entity, or an alternate controller configured per property
(`apartment.data_controller_entity_id`, else `apartment.legal_entity_id`).

| Item | Detail |
|---|---|
| Controller | Each host's legal entity or its configured alternate controller |
| Processor | The UbyHost operator (`config.OPERATOR_*`) |
| Categories of data subjects | Guests staying at the controller's property |
| Categories of personal data | Name, birth date, nationality, permanent residence; travel document and visa numbers (Fernet-encrypted at rest); drawn signature; for a guest under 15: which adult guest signed for them and in which role (parent or guardian / responsible adult); optional passport/ID image or PDF (default **off**); stay dates; submitter IP; the e-mail/phone used to claim the stay; police submission envelopes; Doručenka/error PDFs; when the host uses door codes, the door code and its validity times (encrypted, deleted a day after expiry) |
| Processing operations | Guest registration form, house book, police reporting via UbyPort, claim/reminder e-mail delivery, the guest's receipt, the host confirmation mail (the guest details of each submitted form, document number as the last 4 digits only, sent to the host's contact address on the host's instruction: a workspace switch, on by default, effective only after the host accepted DPA 1.8; the body is rendered at send time and the mail row holds ids only; the host's own mailbox is outside our deletion), storage, backup; on the host's button press, check-in name and address may be copied into that stay's invoice buyer fields |
| Recipients | Police of the Czech Republic (UbyPort) as a statutory recipient; the subprocessors in the `/subprocessors` register; TTLock (Hangzhou Sciener Intelligent Control Technology Co., Ltd.), the host's own lock provider and not a subprocessor, only for properties with door codes on: lock ID, code, validity times, reference number; stored in Germany, company in China ([DOOR_CODES_LEGAL](DOOR_CODES_LEGAL.md)) |
| Transfers | Cloudflare is a global edge network; AWS production is `eu-central-1`; Hetzner Online GmbH (server located in the EU only, Germany or Finland) is the conditional disaster-recovery host, used only if the main hosting is unavailable or for a restore drill; see the register and LD-9 |
| Security measures | `docs/SECURITY.md`; the code-enforced vs operator-configured split is `TOMS.md` (LD-7) |
| Retention | `RETENTION.md` (LD-3); the six-year house-book duty dominates |
| Unfinished form drafts | The fields a guest typed into an unsent check-in form (no photo, no signature), encrypted, keyed to the guest's device by the `ubyhost_draft` cookie; never sent to the police; deleted when the form is sent, else after 7 days or the day after check-out (RETENTION) |

## B. Controller record — the operator's own processing (Art 30(1))

UbyHost is the **controller** for the data below.

| Activity | Data | Purpose | Basis (to confirm) | Retention |
|---|---|---|---|---|
| Host accounts | E-mail address (login), username (internal), display name, TOTP secret (encrypted), recovery-code hashes, last login; login link token hashes (`login_token`, deleted 1 day after expiry); passkey public keys, names, dates and counters (`passkey`, kept until removed by Host or account deleted); WebAuthn challenge hashes (`webauthn_challenge`, deleted 1 day after expiry); urgent-alert devices (`push_subscription`, push address and keys encrypted, removed after 180 days unseen) and queued alerts (`push_outbox`, 30 days), delivered through the browser maker's push service (Apple, Google, Mozilla or Microsoft) with encrypted content | Provide the service | Contract (Art 6(1)(b)) | Life of account + 3 years (audit log 3 years) |
| Billing of hosts (off until `UBYHOST_BILLING_ENABLED`) | `billing_account` (buyer name, address, IČO/DIČ, billing e-mail, plan, apartment count, dates); `platform_invoice` (the printed invoice and its PDF); `bank_payment` (date, amount, VS, payer account and the bank's short name/message). Uploaded ČSOB statements are read in memory and not stored as files; credits that match nothing are kept for the operator to resolve | Invoice the service, match payments, remind and pause unpaid accounts | Contract (Art 6(1)(b)); invoices: legal obligation, accounting law (Art 6(1)(c)) | Billing details: life of account. Invoices and their payments: 10 years from the end of the year of issue (§ 35 zákon 235/2004 Sb.), see RETENTION. Data shared with the operator's accountant (monthly CSV + PDFs) |
| Accepted terms | `legal_acceptance` rows (document, version, time, method, IP, user agent) | Demonstrate acceptance (Art 5(2), 24) | Legal obligation / accountability | Life of account + 3 years |
| Security logs | `audit`, `rate_limit_event`, `alert`, container logs | Operate, secure, investigate | Security (Art 6(1)(f)); legal obligation for some | Audit 3 y; resolved alerts 12 mo; rate-limit 24 h (Havel limits 32 days) |
| Support mailbox | Messages to/from `support@ubyhost.com`, including Havel (AI) hand-offs (summary, note, last 4 host messages) | Answer support requests; receive a copy of each "door code not created" notice sent to a host (property name, stay date, TTLock error; no guest name, no door code) | Contract / legitimate interest | To be confirmed (LD-9 identifies the provider) |
| Host support assistant, Havel (AI) (**LAWYER REVIEW**, off until enabled) | Host's typed question and up to 4 earlier turns, redacted (names not removed), plus property ids, names and cities, sent per message to the configured AI provider (Mistral AI SAS, France, or Anthropic, PBC, USA; **LAWYER REVIEW**, [mistral-ai](drafts/mistral-ai.md)) and not stored by UbyHost; `havel_gap` (redacted question, language, page, no user; may hold a name the host typed); `rate_limit_event` `havel_*` rows (user id, time); one-tap support e-mails | Answer hosts' questions about the app; improve the guide; hand off to support | Legitimate interest, Art 6(1)(f) (balancing in `drafts/havel-ai.md` part 6); hand-off: contract | Chat not stored on the server (kept in the tab's sessionStorage until the tab closes, the host signs out, or 12 h pass); `havel_gap` 90 days; Havel limit rows 32 days; support e-mail as the support mailbox. Processor: Anthropic, PBC, US (see `drafts/havel-ai.md`) |
| Document scanning, OCR (Max plan only) | The guest's own passport/ID photo, read **locally on the server by Tesseract**; the machine-readable zone's check digits must validate before any field is offered, and the read fields (surname, first names, birth date, nationality code, document number) return to the browser as a form prefill only — UbyHost stores nothing from the read, and **no third party receives the photo**; `rate_limit_event` throttle rows for the scan route (address, link, time) | Prefill the check-in form for the guest, who checks every field before saving | Contract (the host's registration service), the guest's own interest | Nothing from the read is stored; the photo keeps its existing retention (RETENTION). No new processor: Tesseract runs in the app's own container. DPIA re-assessment: `docs/UbyHost_workplan/compliance/02_dpia_identity_documents.md` section 8. |
| Public website | `ubyhost_lang`, `ubyhost_csrf` cookies; Cloudflare edge data | Serve the site, security | Strictly necessary under § 89(3) ZEK | Language cookie 1 y; CSRF matches the session |
| Backups | Encrypted `age` snapshots of the database and key; restored to Hetzner Online GmbH (EU) only during a recovery or a restore drill | Disaster recovery | Legal obligation / security | `UBYHOST_BACKUP_RETENTION_DAYS` (30) |
| Stripe Connect, host payment requests and booking-site card checkout (**dormant, off since 22 Nov 2026**, `UBYHOST_PAYMENTS_RETIRED`) | `stripe_account` (onboarding status mirror only — no card numbers); `payment_request` (guest e-mail, optional host note); `site_booking` (booker name and e-mail for confirmation, invoice and cancellation); card data stays at Stripe, Inc. when the feature is live | Run card checkout and payment-request links for hosts when enabled | Contract (Art 6(1)(b)) between host and guest, carried through the processor relationship; to confirm | See RETENTION; feature dormant — no new processing while retired |
| Guest-paid municipal stay fee panel (**LAWYER REVIEW**, plan [stay-fee-guest-payment](../plans/stay-fee-guest-payment.md)) | No new personal data: the fee amount is computed live from the guest record's existing fields (stay dates, birth date, residence) already listed in the guest-data record above; only host configuration is stored on `apartment` (collect toggle, rail list, the host's own Revolut/Stripe link URLs, cash note). UbyHost processes no payment data and stores no payment state — the guest pays the **host** directly (bank transfer QR/IBAN, or the host's own Revolut/Stripe payment link); Revolut (Stripe in v2) are the **host's** processors, not UbyHost subprocessors, so the `/subprocessors` register does not change | Show the guest the amount due and the means to pay the host, who collects and remits to the obec (§3f zákon č. 565/1990 Sb.) | Host's statutory duty (Art 6(1)(c)) carried out through the processor relationship | No new retention — see RETENTION; config lives as long as the property |
| Host product analytics (PostHog Cloud EU) | Host e-mail, workspace name, sign-up UTM labels, sign-up source, funnel stage | Product analytics for the operator | Legitimate interest (Art 6(1)(f)) — **LAWYER REVIEW** | Processor: PostHog, Inc. (EU region); deletion by hand on account deletion until automated (see known-issues) — **LAWYER REVIEW** |
| Guide import from a public page | The public page URL the host pasted (Apify also fetches that URL to render JavaScript pages); code-filtered page text in `guide_import.raw_json` until drafts are written | Draft guest-guide cards from the host's own public guide page | Contract (Art 6(1)(b)) | See RETENTION (`guide_import.raw_json`, `codes_left_out`) | Apify, Inc. (same token as listing import) |
| Channex WhiteLabel API v1 (channel manager for Booking.com, Airbnb and Vrbo) | Booking revisions relayed by Channex (reservation ID, dates, amounts, guest contact fields until acknowledged, then masked as `***` by the one-way PII firewall); rate and availability pushes | Two-way channel management for the host's apartments | Contract (Art 6(1)(b)) — **LAWYER REVIEW** | See RETENTION (`pms_revision_log`, `pms_ari_outbox`, `inbox_thread`) | Channex.io LTD: EU hosting (AWS and DigitalOcean EU regions); EU GDPR data processing agreement, Section 21 — **LAWYER REVIEW** |

## Open questions for counsel

- Havel and Leon (AI): assumptions M1 to M7 about Mistral AI ([drafts/mistral-ai.md](drafts/mistral-ai.md); ZDR not activated, global endpoint, **LAWYER REVIEW**).
- Havel (AI): assumptions A1 to A6 about Anthropic and the support mailbox retention ([drafts/havel-ai.md](drafts/havel-ai.md) part 7).
- Door codes: ship the host-provider copy and confirm TTLock's platform terms ([DOOR_CODES_LEGAL](DOOR_CODES_LEGAL.md) section 9).
- Hetzner (disaster-recovery host, brief 1170): confirm the Hetzner data processing agreement, and whether adding a conditional recovery subprocessor needs the 30-day prior notice to hosts under DPA section 11 (and whether a real outage before the effective date counts as "not practicable"); whether DPA section 11, which names the subprocessors one by one, must name Hetzner.
- The lawful basis for each row above, and the exact retention for the support
  mailbox.
- Whether the operator is also an independent controller for security logs and
  support, and who notifies a breach (see the review's § 7).
- The controller/processor allocation when an admin impersonates a workspace
  (full read/write).
## C. Optional cleaning schedule, on host instruction
Purpose: coordinate property cleaning without cleaner accounts or guest identity.
Data: property/unit name, checkout and next-arrival dates/times, cleaning dates,
encrypted event notes, property instructions, and an encrypted dedicated permanent
door code. Hosts choose exactly which properties a cleaning-company link exposes;
links store a 256-bit token hash and expiry/revocation metadata, expire after 30
days, and expose only the next 30 days. No guest names, reservation summaries,
registration status or contacts are read into this view. Hosts are told that
anyone holding a link can read its property codes, and link revocation does not
rotate a previously disclosed permanent code.
TTLock remains the host's chosen lock provider under the existing documented
instruction; the permanent-code action sends lock ID, an opaque UH Cleaning
reference and generated PIN through the existing EU API client. No guest or
cleaner identity is sent. Codes are not sent by e-mail or to analytics.
Retention and security: [RETENTION](RETENTION.md), [SECURITY](../SECURITY.md).
