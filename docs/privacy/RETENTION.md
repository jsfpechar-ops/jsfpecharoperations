# Retention schedule

**Status:** input for counsel. It matches the code as of this plan; the periods
marked **counsel** are not yet signed off, and the retention job that applies
them ships **dry-run** until `UBYHOST_RETENTION_AUTOPURGE=1` (decision G-D4).

The six-year house-book duty is a floor under § 101 of Act 326/1999 Coll. and,
under the GDPR storage-limitation principle, also a ceiling.

## What the code deletes or minimises

| Data item | Where | Trigger | Period | Mechanism (code path) | Basis |
|---|---|---|---|---|---|
| Guest record (name, DOB, nationality, residence, purpose, stay dates, signature; for a guest under 15 the signing adult's id, role, time and wording version) | `guest` | stay end | 6 years (**counsel**: per-row vs "last entry", G-D4) | `retention.py` guest step → `housebook.purge_expired` | § 101 Act 326/1999 |
| Travel document / visa number | `guest.doc_number_enc` / `visa_number_enc` | stay end | same as guest record | same step | § 101 |
| Optional passport/ID image | `DATA_DIR/passport_photos/…` | verification, archive, or stay end + 30 d | 30 days after stay end | `passport_photos.purge_stale` (12 h sweep); delete on verify/archive | Proportionality (Art 5(1)(e)) |
| Claim e-mail | `reservation_claim.email` | stay end | 30 days (G-D5) | `retention.py` claim-email step | Storage limitation |
| Unfinished guest form (draft) | `guest_form_draft` (encrypted) | last change, check-out | sent: at once; else 7 days after the last change or the day after check-out, whichever is first | `guest_draft.purge` in the 12-hour photo sweep, on read, on send, workspace deletion | Storage limitation |
| Last mailed stay-fee total and pending change | `reservation_claim.fee_*` | stay end | with the claim row | none needed: amount and timestamps only | Storage limitation |
| Reservation e-mail / phone fragment | `reservation.guest_email`, `phone_last4` | stay end | 30 days (G-D5) | `retention.py` reservation-contact step | Storage limitation |
| Submitter IP | `guest.filled_ip` | stay end | 90 days (G-D6, counsel) | `retention.py` submitter-IP step | Dispute evidence window |
| Empty reservations | `reservation` | six-year cutoff | 6 years | `retention.py` empty-reservation step | § 101 |
| Imported listing text (Booking.com, Airbnb: description, house rules, address, check-in times; no guest data); public guide page (Notion): code-filtered text only | `guide_import.raw_json` | fetch | deleted when brief 0348 drafts cards, 7 days at the latest; a failed request row 60 days, other request rows kept without the text as the record of the one import | `guest_guide_import.purge` (`retention.py` guide_imports step) | Minimisation |
| Guest chats with Leon (AI): the guest's messages (e-mails, phone numbers and long numbers removed before storing), Leon's replies, host answers, open questions for the host, the random QR browser id | `guest_chat`, `guest_chat_message`, `guest_question`; cookie `ubyhost_leon` | checkout (stay link) or last message (QR page) | 30 days | `leon.purge` (`retention.py` guest_chats step); cascade when the stay or property is deleted | Minimisation |
| Submission envelopes (XML with doc numbers) | `submission.request_xml`, `response_xml` | submission created | 90 days | `reporting.purge_submission_payloads` (12 h sweep) | Minimisation |
| Orphaned submissions | `submission` | six-year cutoff, no guest points at it | 6 years | `housebook.purge_orphan_submissions` | § 101 evidence |
| Invoices | `invoice`, `invoice_item` | issue date | 10 years | `invoices.purge_expired` | Accounting law |
| UbyHost's own invoices to hosts and the bank payments for them (buyer name, address, IČO/DIČ, e-mail as printed; amount, VS, payer account and message) | `platform_invoice`, `bank_payment` | issue / receipt date | 10 years from the end of the year of issue; when the workspace is deleted the invoice keeps its printed copy and loses the account link | `retention.py` workspace deletion (link only); `retention.py` `platform_invoices` step (`billing_invoices.purge_expired`), first due 2037 | Accounting law (§ 35 zákon 235/2004 Sb.) |
| Billing details and plan (buyer name, address, IČO/DIČ, e-mail; plan, apartments, dates) | `billing_account` | account | life of the account | `retention.py` workspace deletion | Contract |
| Mail rows (the guest receipt and the host confirmation mail hold ids only, no guest field values; the body is rendered at send time) | `email_outbox`, `console_mail_log` | created | 14 days | `mail.purge_old` | Minimisation |
| Audit rows | `audit` | created | 3 years, except `legal_accepted` (G-D7) | `retention.py` audit step | Accountability |
| Acceptance evidence | `legal_acceptance` | account disabled + 3 years | life of account + 3 years (G-D7) | `retention.py` acceptance step | Accountability |
| Resolved alerts | `alert` | resolved | 12 months (G-D7) | `retention.py` alert step | Operations |
| Rate-limit events | `rate_limit_event` | created | 24 hours (G-D7); `havel_*` scopes 32 days (Havel weekly and monthly caps, 0320) | `retention.py` rate-limit step | Security |
| Havel gap questions | `havel_gap` | created | 90 days (0320) | `retention.py` Havel gap step | Storage limitation |
| Login links | `login_token` (hash, account, address, purpose, times) | expiry | 1 day after expiry; deleted with the account | `retention.py` login-token step (`login_link.purge`) | Security |
| Trusted-device cookie `ubyhost_device` (account id and random id, signed) | cookie only; nothing stored server-side | 30 days; cleared by "log out of all devices" | cookie expiry; no server-side purge | `auth.py` `DEVICE_COOKIE` | Security |
| Passkeys | `passkey` | created | until removed by the host or the account is deleted | `retention.py` workspace deletion; cascade | Contract |
| Urgent-alert devices (push address and keys, encrypted; language; device family; last visit) | `push_subscription` | last visit | 180 days unseen; at once when the host turns alerts off, removes the device, logs out on it, or the push service says it is gone; deleted with the account | `retention.py` push step (`push.purge`); workspace deletion | Contract |
| Queued urgent alerts (kind, stay date, property name) | `push_outbox` | created | 30 days | `retention.py` push step; workspace deletion | Operations |
| WebAuthn challenges | `webauthn_challenge` | expiry (5 min) | 1 day after expiry | `retention.py` webauthn-challenge step (`passkeys.purge`) | Security |
| Off-app action tokens | `host_action_token` (HMAC digest, action kind, target id, times) | expiry or use | 1 day after expiry or use | Go retention step `host_action_tokens` (global run only) | Security |
| Door code PIN | `door_code.pin_enc` | code expiry | 1 day after the code expires | `retention.py` door-code-PIN step | Minimisation |
| Extra entry codes (`apartment_entry_code`) | `apartment_entry_code.code_enc` | valid-until or archive | encrypted; deleted 1 day after valid-until or after the apartment is archived; with no end date until the host clears them | `retention.py` entry_codes step | Minimisation |
| Host payment requests (guest e-mail, optional note) — **dormant, off since 22 Nov 2026** (`UBYHOST_PAYMENTS_RETIRED`) | `payment_request` | request paid or expired; workspace deleted | life of the workspace; deleted with the account | `retention.py` workspace deletion; paid/expired rows kept as the host's money trail while the feature is live | Contract |
| Booking-site reservations (booker name, e-mail) — **dormant, off since 22 Nov 2026** (`UBYHOST_PAYMENTS_RETIRED`) | `site_booking` | booking completes or workspace/property deleted | life of the booking row; cascade with the apartment or workspace | workspace deletion cascade; confirmation and invoice mails | Contract |
| Stay-fee guest-pay settings (`apartment.stay_fee_collect`, `stay_fee_guest_rails`, `stay_fee_guest_revolut_link`, `stay_fee_guest_cash_note`, `stay_fee_guest_default_rail`) | `apartment` | property deleted | life of the property | cascade with the apartment | Contract — host configuration only, no personal data. The guest-pay feature stores no payment data (plan [stay-fee-guest-payment](../plans/stay-fee-guest-payment.md)) |
| TTLock connection (UbyHost-made TTLock user, its encrypted password and tokens, cached lock list) | `lock_account` | host removes it, or the account is deleted | until then | Smart locks page Remove; cascade from user_account | Contract |
| Container logs | Docker `json-file` | rotation | 5 × 10 MB per service | `docker-compose.yml` `logging:`; uvicorn access log off (OPS-3) | Security |
| Encrypted backups | `/data/backups`, Drive, S3 | snapshot age | 30 days local/off-site (G-D3) | `backup_data.sh` `UBYHOST_BACKUP_RETENTION_DAYS`; S3 lifecycle | Disaster recovery |
| WAL archives and base backups (WAL-G) | S3 eu-central-1, a dedicated bucket, encrypted on the server before upload; local spool volume `ubyhost-walspool` until uploaded | base backup age | 7 days (`wal-g delete retain FULL 7`); S3 lifecycle deletes objects older than 10 days as a safety net; spool files are deleted right after a confirmed upload | `deploy/lightsail/scripts/walg-backup.sh`; `deploy/lightsail/walg/walg-ship.sh`; S3 lifecycle rule | Disaster recovery |
| PostHog person profile | PostHog Cloud EU | host account deleted | until the host account is deleted; the operator deletes the person in PostHog by hand within 30 days — **LAWYER REVIEW** | manual deletion in PostHog (**People**, search the e-mail, **Delete person**) | Legitimate interest — **LAWYER REVIEW** |
| PMS revision log (Channex booking revision ID, status, receipt time) | `pms_revision_log` | revision received | 30 days after receipt | `retention.PurgePMSData` (standalone helper; not yet in the nightly run, so rows are kept until it is wired) | Contract — **LAWYER REVIEW** |
| PMS ARI outbox (rate and availability pushes) | `pms_ari_outbox` | push row created | `synced` and `failed` rows 30 days after creation | `retention.PurgePMSData` (not yet in the nightly run) | Contract — **LAWYER REVIEW** |
| Smart Pricing price snapshot (computed nightly price per apartment and night; no guest data) | `pms_autoprice_snapshot` | price computed | 90 days after `computed_at` | `retention.PurgePMSData` (not yet in the nightly run) | Operational, no personal data |
| Closed non-stay inquiry threads (Channex messages) | `inbox_thread`, `inbox_message` (cascade) | last message | 180 days after the last message, closed inquiries without a reservation | `retention.PurgePMSData` (not yet in the nightly run) | **LAWYER REVIEW** (basis not yet set) |

## Cleaning operational data
- `cleaner_turnover_state.issue_note_enc`: encrypted free-text note a cleaner adds when reporting an issue; wiped 30 days after the cleaning date, with the cleaning notes. The `state` enum holds no personal data.
- `cleaning_event.notes_enc`: encrypted cleaning-only notes; wiped 30 days after
  the scheduled date by the existing retention runner, including its dry-run
  behavior. Minimal source IDs/override/dismissal records remain with the
  reservation so reimport cannot undo a dismissal.
- `cleaning_property.instructions` and optional turnover times: until changed
  or the property is deleted. Hosts are told these are shared operational text.
- `cleaning_code.pin_enc`: permanent property access code, encrypted while
  configured. Manual removal wipes it; confirmed TTLock revocation wipes it.
  Uncertain provider operations retain encrypted candidates for reconciliation.
  The guest PIN expiry step never touches cleaning codes.
- `cleaning_share`: only token hashes, property scope, expiry/revocation and
  timestamps. Default expiry 30 days; rows purged 30 days after expiry.
- No cleaner names, claims, completion records, photos or unlock logs.

## Copy alignment (pending counsel)

The published copy still says the six-year clock runs "from the last entry" in
one place while the code computes it per guest from the stay end. The strings to
reconcile are `privacy_retention_body` in `i18n.py`, § 11 of
`privacy_policy_i18n.py` and § 15 of `dpa_i18n.py`. LD-3 lists these as
LEGAL-GATED COPY but gives no replacement wording, so they were left as the
approved text; counsel must supply the wording (see `docs/archive/FOLLOWUPS.md`). The same
change covers the false "encrypted backups" claim in those two documents.