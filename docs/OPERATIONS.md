# Operations runbook

How the machinery behind the three product steps actually behaves, for whoever
is holding the pager. Deployment mechanics live in
[DEPLOYMENT.md](DEPLOYMENT.md) and [LIGHTSAIL.md](LIGHTSAIL.md); environment
variables live in [ENVIRONMENT.md](ENVIRONMENT.md). This file covers the things
you need when something has gone wrong and the answer is not in either.

## Contents

- [Scheduled jobs](#scheduled-jobs)
- [The `submit_state` state machine](#the-submit_state-state-machine)
- [UbyPort error codes, and what 112 and 150 really do](#ubyport-error-codes-and-what-112-and-150-really-do)
- [The host notification e-mail](#the-host-notification-e-mail)
- [Guest e-mail](#guest-e-mail)
- [Stay fee](#stay-fee)
- [Alert kinds](#alert-kinds)
- [Schema migrations](#schema-migrations)
- [If the secret key is lost or rotated](#if-the-secret-key-is-lost-or-rotated)
- [Retention and what is actually deleted](#retention-and-what-is-actually-deleted)
- [Backup and restore](#backup-and-restore)
- [Logs](#logs)

## Scheduled jobs

**Production (Go cutover):** with `UBYHOST_SCHEDULER=go`, `go/internal/scheduler`
enqueues rows on the same Europe/Prague intervals as the historic Python
`App/app/scheduler.py:start()` schedule. `go/cmd/ubyhost-web` runs
`jobs.Run` as one in-process poller for every kind in `UBYHOST_GO_JOB_KINDS`
(must match `UBYHOST_JOB_QUEUE_KINDS`). The operator console lists each kind's
last success; it calls a job late when that time is older than twice its
interval ([interval table](context/job-ownership.md)). On-demand kinds registered
with `registerAlwaysJob` (today `workspace_export`) poll every five minutes even
when omitted from those env lists. Set `UBYHOST_ENABLE_SCHEDULER=0` to disable
all scheduled enqueue and polling.

**Historic Python path:** a separate `worker` container ran
`BackgroundScheduler`; kept here only where behavior below still names Python
modules.

| Job id | Interval | What it does |
| --- | --- | --- |
| `ical` | `UBYHOST_ICAL_POLL_MINUTES` (60) | Re-reads every active calendar feed and reconciles reservations. |
| `submit` | `UBYHOST_SUBMIT_SWEEP_MINUTES` (10) | Sends everything currently sendable for apartments not in `manual` mode. First, for every apartment in any mode, it rewrites a send that crashed (a `running` batch with no live claim) to `outcome_unknown`, which raises the critical `submission_outcome_unknown` alert; that pass sends nothing. |
| `deadlines` | 30 min | Raises and clears `deadline` alerts for stays running out of statutory time. Then runs the filing watchdog (WP23, `app/filing_watchdog.py`): a stay with a foreign guest UbyPort has not accepted and less than 24 h to its deadline (or past it) gets one `deadline_at_risk` mail to the host, the operator gets a `deadline_digest` at most every 72 h, and `UBYHOST_HEARTBEAT_FILING_URL` is pinged (`<url>` if none at risk, `<url>/fail` otherwise). A guest the host marked "filed by hand in UbyPort" on the stay page counts as filed. A stay whose guests have arrived, with no guest entered and less than 24 h to its deadline, is "unknown risk": the host gets the `deadline_at_risk` mail once in its "no guest details yet" variant and the digest lists it in its own section, but it never makes the heartbeat `/fail` (Czech guests owe no report). |
| `mail` | 5 min | Expires 30-minute claim holds, drains the guest e-mail outbox, sends day-before reminders, purges mail rows older than 14 days. |
| `photo_sweep` | 12 h | Deletes passport images for stays that ended more than 30 days ago, plus orphaned files, and blanks the request/response envelopes on submissions older than 90 days. |
| `retention` | daily 03:30 | Computes the retention schedule (BE-2/BE-3): counts the guest rows past the six-year cutoff, the invoices past ten years, and the claim e-mail / reservation contact / submitter-IP minimisation sets; audits the counts; and raises the "records reach the end of their retention period soon" notice. **Changes nothing** unless `UBYHOST_RETENTION_AUTOPURGE=1`. |

Behaviours to know:

- **The `ical` job starts about 20 seconds after boot** and then runs every
  `UBYHOST_ICAL_POLL_MINUTES`.
- **A calendar is imported one stay per booking, first occurrence only.** A
  booking ID repeated in one document is imported once (`feed_duplicate_uid`);
  a booking that repeats itself with `RRULE`, `RDATE` or `EXDATE` is imported as
  its first occurrence only (`feed_recurring_event`); a stay whose summary reads
  as a block is skipped when it is new, but an existing stay that starts
  matching that wording is kept and left `active` rather than cancelled.
  Recurrences are never expanded, because inventing stays would invent reporting
  deadlines the calendar never confirmed.
- **A job that raises is logged and raises a `job_failed` alert.** Each job body
  catches `Exception`, writes `log.exception`, and raises a `job_failed` alert —
  critical for `submit` and `deadlines`, warning otherwise. The alert is shown
  to every host and is cleared on the next successful run of that job
  (`App/app/scheduler.py`).

The dashboard's "last updated" timestamp is a single global setting, not
per-host, and there is no staleness threshold or alert behind it. It is the only
in-app signal that polling has stopped.

The Cloudflare origin client certificate (docs/CLOUDFLARE.md, Authenticated Origin Pulls) is not renewed automatically. The owner renews it before it expires: Cloudflare e-mails at 30 and 14 days; an expired certificate makes Caddy in enforce mode drop every request.

Expiry date: set by the owner after runbook step 5.

## Stay fee

The host-only stay-fee remittance tool is optional per property; a zero rate
keeps it off. From **Stay fees**, review the period, then download the council
report PDF and register CSV. The payment QR is prepared for the host to pay the
council; UbyHost does not collect guest payments, file reports or make that
payment. Downloads reflect the current property settings and fee decisions, so
keep the copies that were filed if those settings later change.

## The `submit_state` state machine

One value per guest row, defined in `App/app/reporting.py`. It is the record of
whether that individual has been reported.

**Source of truth.** The `TRANSITIONS` table in `App/app/reporting.py` and the
pin test `App/tests/test_sm_guest_submit_state.py` say what the code does. This
section describes them. If this section and the table differ, the table is
right and this section is stale. The test fails when a writer is added, removed
or changed without the table; it does not read this section.

This section lists what happens today. Four moves carry a ruling by the owner
(2026-11-11), listed at the end of this section.

| State | Meaning |
| --- | --- |
| `pending` | Not yet accepted by UbyPort. The default, and where a record sits between the guest signing and the next sweep. |
| `sent` | UbyPort holds this record. The sweep never resends it. A host resend or a hand-filing undo can still move it (see the table). |
| `error` | Rejected in a way that correcting the data can fix. |
| `blocked` | Rejected with a code that resending will not fix: a header-level 150, or a code the code book calls non-correctable. A record-level 150 does **not** give `blocked`: it gives `sent`. 112 is an accept, not a refusal; see the next section. |
| `not_required` | Czech national: house book only, no reporting duty. |

### Writers

Each move below is made by one of these. `UbyPort outcome` means the answer to
a send is written back to the guest rows.

| Short name | Python | Go |
| --- | --- | --- |
| outcome | `App/app/reporting.py:plan_outcome`, applied by `submit_batch` | `go/internal/ubyport/outcome.go:PlanOutcome`, applied by `RecordOutcome` in `go/internal/ubyport/store.go` |
| collect | `App/app/reporting.py:collect_sendable` | `go/internal/ubyport/collect.go:CollectSendable` |
| hand mark | `App/app/reporting.py:mark_filed_by_hand` | none |
| hand undo | `App/app/reporting.py:undo_filed_by_hand` | none |
| host edit | `App/app/routes/admin.py:guest_update` | none |
| guest form | `App/app/routes/guest.py:guest_form_save` | none |

The outcome write has no state test in its SQL, so it can move a guest from any
state. Collect also writes without a state test; it only acts on `pending`,
`error` and `blocked` guests. The hand mark, hand undo, host edit and guest form
writes only apply if the row still has the state they read.

### Moves

Every move in `TRANSITIONS`: 19 from-to pairs. A write that leaves the state the same
is not a move and is not listed.

| From | To | Made by | When |
| --- | --- | --- | --- |
| `pending` | `sent` | outcome (Python and Go); hand mark | Outcome: no error codes, only codes of severity 0-2, or a record-level duplicate (150). Hand mark: the host marks the guest as filed by hand. |
| `pending` | `error` | outcome (Python and Go) | A correctable refusal. |
| `pending` | `blocked` | outcome (Python and Go) | A non-correctable refusal that is not a record-level duplicate. |
| `pending` | `not_required` | collect (Python and Go); host edit; guest form | The nationality is not reportable. |
| `error` | `sent` | outcome (Python and Go); hand mark | As for `pending` to `sent`. |
| `error` | `blocked` | outcome (Python and Go) | A non-correctable refusal. |
| `error` | `pending` | host edit; guest form | A correction. Rule 10.4(5): a corrected record must be sendable again. |
| `error` | `not_required` | collect (Python and Go); host edit; guest form | The nationality is not reportable. |
| `blocked` | `sent` | outcome (Python and Go); hand mark | As for `pending` to `sent`. The outcome only reaches a `blocked` guest on a host resend. |
| `blocked` | `error` | outcome (Python and Go) | A correctable refusal, on a host resend. |
| `blocked` | `pending` | host edit; guest form | A correction. For a guest blocked as a duplicate this changes with brief 1121 (see 1 below). |
| `blocked` | `not_required` | collect (Python and Go); host edit; guest form | The nationality is not reportable. |
| `sent` | `pending` | hand undo | The host undoes a hand filing; the guest returns to the state it had before, or `pending`. |
| `sent` | `error` | hand undo; outcome (Python and Go) | Undo to a prior `error`; or a host resend that came back refused. Kept for now (see 3 below). |
| `sent` | `blocked` | hand undo; outcome (Python and Go) | Undo to a prior `blocked`; or a host resend refused with a non-correctable code. Kept for now (see 3 below). |
| `not_required` | `pending` | host edit; guest form | The nationality is now reportable. |
| `not_required` | `sent` | outcome (Python and Go) | A guest who is reportable but still marked `not_required` was sent. Intended (see 4 below). |
| `not_required` | `error` | outcome (Python and Go) | Same. |
| `not_required` | `blocked` | outcome (Python and Go) | Same. |

No writer moves `sent` to `not_required`. A host edit of a `sent` row saves the
fields and keeps the state; collect skips a `sent` row.

A new guest row starts `pending`, or `not_required` for a Czech national. It is
inserted by `guest_create` (`App/app/routes/admin.py`), `guest_form_save`
(`App/app/routes/guest.py`) and the setup-guide demo (`App/app/demo.py:_guest`).
Go never inserts a guest.

### Rules that go with the moves

- **Accepted.** A record with no error codes, or only codes of severity 0-2
  (for example 112, reported late), becomes `sent`.
- **Duplicate.** A duplicate answer in the record's own codes (150, or a code
  the code book names as a duplicate) becomes `sent`, not `blocked`. A
  duplicate named only in the batch header becomes `blocked`. Intended
  (see 2 below).
- **Host edit.** A host edit of a reportable guest in `error`, `blocked` or
  `not_required` sets `pending`, clears the stored error text and sets
  `submit_attempts` to 0. It also stamps `identity_verified_at`. The guest form
  does the same reset when the guest saves their own form.
- **Collect.** When the nationality is not reportable, collect sets
  `not_required` on any state except `sent` and `not_required`. This happens
  during every sweep, not only on an edit.
- **Nothing changes state when the automatic sweep gives a record up.** After
  `SUBMISSION_MAX_AUTO_ATTEMPTS` refusals the sweep stops offering the record,
  but the row stays `error` and a host send still works.
- **A transport failure changes nothing.** The guest stays `pending` and the
  `submission` row is marked `transport_error`, so the next sweep retries. Rule
  10.2(e) forbids losing the queue on a network blip.
- **Resend.** A host resend of a `sent` or `blocked` guest needs an explicit
  confirmation in the UI. Collect skips a `blocked` guest whose stored error
  text names a duplicate, even on a resend, and skips a `sent` guest filed by
  hand. That skip depends on the stored error text, which an edit clears (see 1
  below).
- **Edit and delete of a `sent` row.** The guest form and the host delete
  paths refuse a `sent` row. The host edit saves it and keeps the state.

### Rulings

The owner ruled on these on 2026-11-11. Brief 1118 gives an example for each.

1. A guest blocked as a duplicate returns to `pending` after any host or guest
   edit, which removes the refusal to resend. This is today's behaviour.
   Changes with brief 1121: an edit that changes no field reported to the police will
   leave the guest `blocked`; an edit to a reported field may still reset it.
2. A record-level duplicate (150) becomes `sent`. Intended: it follows the
   police letter of 24 September 2026 (C2) cited in the comment in
   `plan_outcome`.
3. `sent` can move to `error` or `blocked` after a host resend is refused. Kept
   for now: it shows the host that the correction was refused. Known cost: the
   guest shows as not filed although the register holds the first record.
4. A reportable guest still marked `not_required` can be sent. Intended: it is
   the safe direction for the filing duty.

## UbyPort error codes, and what 112 and 150 really do

Codes come back as a `;`-separated string per record. The authoritative code
book is fetched from the service with `DejMiCiselnik(Chyby)` and cached in the
`codelist` table; `App/app/ubyport/errors.py` holds the handful that must be
understood even with an empty cache.

**The severity rule.** The Foreign Police answered in writing (ŘSCP letter
CPR-34587-2/ČJ-2026-930023, 24 September 2026, A1-A2) that the code book is
complete and binding, and that the outcome depends only on each code's
severity ("síla chyby"):

| Severity | Police name | What it means | UbyHost |
| --- | --- | --- | --- |
| 0 | INFORMACE | Accepted; the user is told | `sent`, notes shown on the report |
| 1 | OPRAVA | Accepted; correct the value in your own records | `sent` |
| 2 | INF OPRAVA | Accepted; correct and inform the user | `sent` |
| 4 | CHYBA UŽIVATELE | **Not accepted**; user informed | `error` (or `sent` for a duplicate) |
| 5-6 | CHYBA UŽIVATELE | **Not accepted**; processing of the record or the connection ends | `error` / `blocked` |

The severity is the `TextKratkyCZ` column of `DejMiCiselnik(Chyby)` (appendix 5,
section 5.3.2) and is cached in `codelist.extra`. Refresh the code lists on the
property page to load it. Until then `KNOWN_SEVERITY` in
`App/app/ubyport/errors.py` covers 1, 112 and 150, and **a code with no known
severity counts as not accepted**. Among refusals, substring matching on the
code book text (`duplic`, `pozd`, `late`) still marks the ones resending cannot
fix.

Each send writes one `submission` row. Its `state` is what the call itself
produced, and it is independent of the guest's `submit_state` above:

| `submission.state` | Meaning |
| --- | --- |
| `ok` | At least one record was accepted for the first time and no error codes came back. A Doručenka or a stamp is expected; `receipt_missing` fires if neither arrived. |
| `ok_duplicate` | Every record was already held by the register (code 150). A success, but nothing new was filed and no Doručenka exists for this call — see below. |
| `partial` | Some records were accepted for the first time and some were not. |
| `error` | Records came back refused (severity 4-6). The guest stays `error` until the host fixes the data. |
| `transport_error` | The service could not be reached, or answered with a fault. Nothing was filed. |

A `partial` row whose only rejection is a duplicate is still `partial`: the
duplicate half is settled, the other half is not. `ok_duplicate` is reserved for
a call where duplicates were the *whole* result.

The two codes that matter:

**150 — duplicate.** The register already holds this record. The app treats
that as proof of acceptance and sets the guest to `sent`, backfilling
`submitted_at` if it was empty. This is intentional and it is also the recovery
path for a submission whose HTTP response was lost: the retry comes back as a
duplicate, and the record correctly lands as reported.

The consequence to be aware of: a duplicate files nothing new, so the
`submission` row for that call is recorded in state `ok_duplicate` — a success,
but not the same thing as a first-time accept — and it carries **no Doručenka**,
because a duplicate response has none. `guest.receipt_submission_id` therefore
points at the submission that actually holds the confirmation, and the Reports
detail page links to it. If you need the receipt for such a record, follow that
link; if there is none, the app says so rather than implying a missing document.

A submission row is `ok` only when at least one record was accepted for the
first time *and* the service returned no error codes. `ok` with no stamp and no
Doručenka behind it raises the `receipt_missing` warning — the register has the
record and we hold no proof of it.

**112 — reported late (accepted).** The Foreign Police answered in writing
(24 September 2026, A4-A5 and B2-B3): 112 is "Oznámeno pozdě", severity 0. The
register **holds** the record; it was only filed after the deadline. The guest
goes to `sent` and is never resent, because a resend would be a duplicate.
An earlier reading of 112 as a "critical transmission error, batch not
received" is withdrawn. A batch that really did not arrive gets no Doručenka at
all (B1); that is the `outcome_unknown` / `transport_error` path, not a code.

**Refused records are not resent blindly.** The police warn (B2-B3) that
programs which send the same refused record every day raise the host's error
count, and the police then contact the host. So **the automatic sweep offers a
refused record once**: after one refusal it stops (`submit_attempts`), the stay
gets a warning card naming the guests, and the record waits for the host.
Nothing is lost and nothing is marked permanently rejected. Correct the guest
card (the mandatory fields and allowed characters are in appendices 3 and 5 of
the Provozní řád, and in the police "Tabulka povolených znaků"), then **send
the stay again by hand**, which always works. Saving the guest form also
resets the count. Send only the refused records again, in a new batch (C3).

**Duplicate key.** The police compare dates from-to, surname, first name, date
of birth, nationality, travel document number and purpose of stay (A3). Note,
visa number and address are **not** compared, so correcting only those after an
accept still produces a duplicate. There is no duplicate limit, but the police
review error rates; after an unclear outcome they recommend resending and
reading a duplicate answer as proof of acceptance (C2). Many deliberate
duplicates from one property: send them a short informative e-mail.

**Lost Doručenka.** If a record reached the police but the receipt never came
back (C1), ask the Oddělení CIS by data box or e-mail for the receipt and for
confirmation that the record was filed. The police confirmed one such case for
UbyHost on 2 October 2026 (CPR-35040-2/ČJ-2026-930023: 6 of 6 accepted).

**Batch size.** At most 32 records per batch; read the live value with
`MaximalniDelkaSeznamu` (D1-D2). There is no daily limit.

The `request_xml` and `response_xml` columns on the `submission` row hold the
exact envelope sent and received. They are the authoritative record for an
incident, and they contain guest passport numbers in cleartext — treat a copy
of them as you would a copy of the passports.

## The host notification e-mail

When a filing fails, the alert banner is only useful to someone who is looking
at the app. The host may not be — so the same event also sends an e-mail to the
property's contact address (`legal_entity.contact_email`, the address used by
the day-before reminder too). There is **no per-user address**: `user_account`
has no e-mail column, so the legal entity's contact address is the only host
address the app has.

The message is composed in `App/app/mail_notify.py` and queued as kind
`submission_problem`. It is sent from two places in `reporting.py`:

| Trigger | Message says |
| --- | --- |
| UbyPort could not be reached (`transport_error`) | Nothing from this attempt reached the register. An interrupted connection clears itself when the report is sent again. |
| UbyPort answered with rejections (`error` / `partial`) | The reason UbyPort gave, then: open the stay, check nationality, date of birth and document number against the travel document, and send again. |

It carries the UbyHost logo, links to **every stay in the batch** and to the
Doručenka, and the same links in a plain-text part, so it reads correctly in a
client that strips markup. The batch's stays come from `submission.guest_ids`
(the batch frozen at send time), not from `guest.submission_id`, which a later
resend overwrites.

Behaviour worth knowing:

- **One mail per property per Prague day.** The idempotency key is
  `submission_problem:{apartment_id}:{local date}`, so a retry loop that fails
  every ten minutes does not send a hundred mails. A second failure the same day
  updates the alert and sends nothing further; a failure the next day sends a
  fresh mail.
- **It is best-effort.** The composer catches every exception and logs
  `submission_problem_mail_failed`. A missing or malformed contact address, a
  template bug, or a broken database read must never turn a filing failure into
  a filing crash. The alert is still raised either way.
- **The raw transport error is not in the mail.** `connection reset by peer`
  is not host copy; it lives in the alert `detail` and on the submission row,
  where someone can act on it.
- **Success sends nothing.** Only a failure or a partial does.
- Delivery goes through the normal outbox, so it retries like any other mail
  and raises `mail_failed` if it exhausts its attempts. The owner's Settings →
  Mail view shows the message, and the HTML part can be previewed there in a
  sandboxed frame.

## Guest e-mail

Every message a guest receives is composed in `App/app/mail_notify.py`, queued
through the outbox in `App/app/mail.py`, and sent as **multipart/alternative**:
a plain-text part that stands on its own plus an HTML part built on the same
card shell as the host notice — the UbyHost logo, the stay details, and one
button pointing at the link the message is about. The text part is never
dropped and never says "view this in HTML".

| Kind | Sent from | When | Call to action |
| --- | --- | --- | --- |
| `claim` | `claim.start_claim` | The guest gives an address and starts a claim | The magic link `/l/{token}/{id}/claim` |
| `claim_resend` | `claim.start_claim` | The same guest asks for the link again | The magic link, with resend wording |
| `completion` | `claim.maybe_notify_completion` | The claim is confirmed; also CC'd to the host contact | The stay overview `/l/{token}/{id}` |
| `reminder_guest` | `claim.sweep_reminders` | One day before arrival, while the claim is unfinished | The stay overview, or a fresh magic link if one is still live |
| `reminder_host` | `claim.sweep_reminders` | One day before arrival, while the claim is unfinished | The host's stay view |

Rules that matter operationally:

- **The guest is always pointed at their host, never at UbyHost support.** The
  footer names the property and the legal entity's contact address and phone.
  `support@ubyhost.com` must not appear in guest copy — the guest has no
  relationship with us.
- **A guest message is translated; a host message is not.** Guest copy follows
  the reservation's `lang` (`en`/`cs`); host copy is English regardless of the
  host's UI language. New guest strings go in `App/app/i18n.py`, host strings in
  `App/app/host_i18n.py`, and **both languages land in the same commit** — the
  catalogues are at exact key parity and a missing key renders as its own name.
- **The magic link is never recoverable after confirmation.** Only the token
  *hash* is stored, so a reminder cannot re-issue the original link; it either
  links to the stay overview (which works on the device that confirmed) or to a
  freshly minted link when one is still live. The composer documents this.
- **The secret is not in the stored payload.** The queued HTML carries
  `{{claim_secret}}`, substituted at delivery time from the encrypted secret.
  If the secret cannot be decrypted the row stays `QUEUED` and retries rather
  than going out with a dead link.
- **A composer bug must not cost the guest their link.** `claim._guest_mail_content`
  catches every exception, logs `guest_mail_compose_failed`, and falls back to
  the plain-text body it would have sent anyway — with a working link.

Deliverability is deliberate and should not be "improved" casually: the logo is
the only remotely fetched resource (no tracking pixel, no link rewriting); there
is **no** `List-Unsubscribe` and **no** `Precedence: bulk`, which are wrong for
transactional mail and are themselves bulk signals; and the `From` header
carries the display name `UbyHost <noreply@ubyhost.com>` rather than a bare
address. See [SES.md](SES.md).

## Alert kinds

Every alert has a level, a kind, and a dedupe key. An unresolved alert with a
given dedupe key is unique (enforced by a partial index), so re-raising updates
rather than duplicates. Alerts are cleared by the code path that fixes the
condition, not by time.

| Kind | Level | Raised when | Cleared when |
| --- | --- | --- | --- |
| `deadline` | critical / warning | A stay is overdue or due now with data still missing. | The stay reaches `reported` or `not_required`. |
| `submission_transport` | **critical** | UbyPort could not be reached, or returned a fault. | The next successful call to that apartment's endpoint. |
| `submission_rejected` | **critical** | UbyPort did not accept one or more records. | A later submission for that apartment comes back clean — including one that only produced duplicates. |
| `receipt_missing` | warning | UbyPort accepted records for the first time but returned neither a Doručenka nor a stamp, so the register holds them and we hold no proof. | A submission for that apartment returns a Doručenka or a stamp. |
| `submission_immediate` | warning | An automatic send triggered by form completion threw. | Not auto-cleared; resolve by sending successfully. |
| `apartment_setup` | warning | UbyPort settings are incomplete, so nothing can be reported for that apartment. | The settings validate. |
| `feed_error` | warning | A calendar could not be fetched or parsed. | The next successful parse of that feed. |
| `feed_duplicate_uid` | warning | A feed lists the same booking ID twice, so only the first entry was imported and one of the two stays may be missing. | A later sync of that feed returns each booking ID once. |
| `feed_recurring_event` | warning | A feed repeats a booking (`RRULE`/`RDATE`/`EXDATE`), so only the first occurrence was imported. | A later sync of that feed returns no repeating event. |
| `moved_after_report` | warning | A feed moved a stay's dates **after** the stay had already been filed, so the register holds the old dates. | Not auto-cleared; the host checks the new dates and resends. |
| `cancelled_after_report` | warning | A stay vanished from the feed, or was cancelled in it, **after** it had already been reported. | Not auto-cleared; the host decides whether it was cancelled or moved. |
| `cancelled_filing_unconfirmed` | warning | A stay was cancelled in the calendar (or vanished) while a guest of it was in a `running` or `outcome_unknown` filing, so the register may hold guests of a cancelled stay. A `running` filing younger than 30 minutes defers the cancel instead. | Not auto-cleared; the host checks UbyPort. |
| `guest_incomplete_checkin` | warning | Check-in day arrived with the guest's form still incomplete. | — |
| `guest_pin_abuse` | warning | Repeated wrong PIN attempts on an apartment's guest link. | — |
| `mail_failed` | warning | A queued guest e-mail exhausted its attempts. | — |

`submission_transport` and `submission_rejected` are the two criticals. Either
one means a filing did not land.

## Schema migrations

The schema is PostgreSQL 17, managed with Goose. Migration files live in
`migrations_pg/`. `deploy/lightsail/scripts/deploy.sh` applies them with
`ubyhost-go migrate apply --expect-database ubyhost` (the Compose service
`ubyhost-go`, which runs the `ubyhost-web` binary) **before** the new Go slot
becomes healthy. The old slot keeps serving until then.

Rules that follow from this:

- **Add-only for standard deploys.** Because the old slot serves during the
  blue/green switch and during rollback, a normal deploy may only add objects:
  new tables, columns and indexes. Destructive changes (`DROP TABLE`,
  `DROP COLUMN`, breaking type changes) must not ride a standard blue/green
  deploy. They need a separate maintenance window, a verified backup restore
  drill, and code that no longer references the dropped object.
- A schema change is a new file in `migrations_pg/` (AGENTS.md hard rule 5).

One change could not be made by adding a column alone. `guest.doc_number` and
`guest.visa_number` are now stored encrypted in `doc_number_enc` and
`visa_number_enc`, and an added column arrives empty — it does not carry the
existing rows across. The release that introduced the pair also ships
`App/scripts/migrate_encrypt_doc_fields.py`, which `deploy.sh` now runs on every
deploy (BE-11; it is idempotent). To run it by hand, or to check whether any
plaintext numbers remain:

    .venv/bin/python scripts/migrate_encrypt_doc_fields.py --dry-run
    .venv/bin/python scripts/migrate_encrypt_doc_fields.py
    .venv/bin/python scripts/migrate_encrypt_doc_fields.py --check

On PostgreSQL the same flags are available on Go (brief 1780, tranche A; deploy
still calls Python until the switch): from the `go/` tree with
`UBYHOST_DATABASE_URL` set, `ubyhost-web migrate-encrypt-doc-fields` with the
same `--dry-run`, `--check`, or `--rollback` options.

It is idempotent and safe to re-run, and it blanks the plaintext column as it
goes. Until it has run, the numbers are still in the clear in that database;
the app keeps reading the plaintext column as a fallback so nothing breaks in
the meantime.

It refuses to run at all when no key is established — that is, when
`UBYHOST_SECRET_KEY` is unset and there is no `secret_key` file in
`UBYHOST_DATA_DIR`. Encrypting under a key this process invented would leave
every document number unreadable to the app, so the script stops instead. Run it
with the same `UBYHOST_SECRET_KEY` and `UBYHOST_DATA_DIR` the app runs with.

The plaintext is not just overwritten in place: every connection the app opens
sets `PRAGMA secure_delete = ON`, and the script vacuums the file once it has
blanked anything, so the numbers are not left readable in the freed pages of the
SQLite file. The same applies to a deleted guest row — with `secure_delete` on,
deleting the row overwrites its bytes.

### Rolling back before the encryption release

The plaintext column stops being written, so an older release — which reads only
`doc_number` — would file an empty `cDocN` with the police. Decrypt the numbers
back into the plaintext column **before** rolling the code back:

    .venv/bin/python scripts/migrate_encrypt_doc_fields.py --rollback --dry-run
    .venv/bin/python scripts/migrate_encrypt_doc_fields.py --rollback

It needs the same key as the forward run and is idempotent: a row with no
ciphertext is left alone. Re-run the forward migration when you return to the
encrypted release.

`deploy/lightsail/scripts/deploy.sh` dry-runs the new schema against a copy of
the live database before switching over. Do not skip it.

## If the secret key is lost or rotated

`UBYHOST_SECRET_KEY` (or `data/secret_key`) signs cookies and CSRF tokens, and
derives the Fernet key that encrypts **UbyPort web-service passwords, host
TOTP secrets and guest travel-document numbers**. Losing it or changing it has
a wide, and partly silent, blast radius.

What happens, in the order you will notice it:

1. Every host session is invalid — everyone is logged out.
2. Every guest PIN cookie, claim cookie and ownership cookie is invalid.
   Guests mid-registration will be asked for the PIN again; a guest who had
   confirmed a claim keeps their access, because that lives in the database.
3. Stored TOTP secrets cannot be decrypted. Since production forces 2FA, a host
   whose secret is undecryptable needs their recovery codes, or an
   administrator to reset their second factor.
4. **Reporting stops, quietly.** `db.decrypt_secret` returns an empty string
   rather than raising, so each apartment fails its setup validation, raises an
   `apartment_setup` warning, and every send returns `not_configured`. Nothing
   is lost and nothing is sent. The deadline clock keeps running.
5. **Stored guest document numbers will not decrypt either, and this one is
   loud.** `db.decrypt_field` raises instead of returning empty, so opening a
   guest, exporting the house book or filing to the police fails with an error
   the host can see. That is deliberate: an empty `cDocN` filed with the police
   is worse than a visible failure. Restoring the old key clears it.

Recovery:

1. If the old key still exists anywhere — a backup of `data/secret_key`, the
   old `.env` — restore it. That undoes all four items above. Back up the key
   and the database **together**; a database without its key is only partly
   usable.
2. Otherwise, sign in as an administrator (the bootstrap admin password is
   unaffected; it is a hash, not an encrypted value).
3. Re-enter the UbyPort web-service password for **every** apartment. Check
   each one with the Test-connection button. Watch for the `apartment_setup`
   alert clearing.
4. Re-enrol 2FA for every host account that had it, or issue new recovery
   codes.
5. Run a manual send for anything that queued up while reporting was blocked,
   and check the deadline alerts before assuming you are caught up.

Rotating deliberately is the same procedure, done in a maintenance window, with
step 1 skipped. Do not rotate without allocating time for steps 3 and 4.

## Retention and what is actually deleted

Automatic:

- **Passport images** — every 12 hours, for stays that ended more than 30 days
  ago, plus orphaned files. Also deleted immediately when a host confirms a
  guest's identity against the document, and when the guest is archived or
  deleted: archiving keeps the row but hides it, and the scan existed only for
  the check the host has now made. The 30-day sweep is the backstop for a host
  who never pressed Verify.
- **Mail rows** — `email_outbox` and `console_mail_log` older than 14 days.
  A stored body never holds a working claim link: the secret is kept beside it
  in the payload, encrypted, and put back when the message is sent. The sweep
  still matters for the rest of the body — the guest's address, the apartment
  name, the stay dates — but a row that outlives its welcome cannot be used to
  open someone's registration.
- **Submission envelopes** — `submission.request_xml` and `response_xml` are
  blanked 90 days after the submission was created, by the 12-hour sweep and by
  the Settings button. These envelopes hold every reported guest's name, birth
  date and travel-document number, so this is the clock that matters for the
  reported data. The Doručenka (`receipt_pdf`), the error PDF and the pseudo
  stamp are **kept**: they are the evidence the host has to be able to produce,
  and none of them carries guest data.

Manual only:

- **Expired house-book records** — the six-year duty is displayed per record and
  computed from the end of each stay. The `retention` job runs daily (BE-2) and
  **only counts and audits** what is due; it deletes nothing until
  `UBYHOST_RETENTION_AUTOPURGE=1` is set when the owner accepts WP22 (G-D4).
  It raises a "records reach the end of their retention period soon"
  notice for records due within `UBYHOST_RETENTION_NOTICE_DAYS` (30). The
  Settings "purge expired records" button is the same code path with deletion
  forced for that owner, and it also clears the passport images and blanks the
  submission envelopes described above, so a host who never presses it is still
  covered by the sweeps.

Deleted by either path:

- **Orphaned submission rows** — a submission that no surviving `guest` row
  points at, and that is itself older than the six-year cutoff, is deleted by
  the retention purge. `guest.submission_id` is `ON DELETE SET NULL`, so once
  the guests age out the row is unreachable from every screen. The cutoff is
  applied here so that deleting a guest by hand cannot take a recent Doručenka
  with it.

Minimised by the retention job (BE-3, and only once `UBYHOST_RETENTION_AUTOPURGE=1`):

- **`guest.filled_ip`** — nulled 90 days after the guest's stay end (G-D6).
- **`reservation_claim.email`**, **`reservation.guest_email`** and
  **`reservation.phone_last4`** — nulled 30 days after the stay end (G-D5).
  `email_masked` is display-only and is kept. Code that could send to these
  fields treats a NULL as "no address on file" and sends nothing.
- **Empty reservations** past the six-year cutoff, with no `guest` rows, are
  deleted; their `reservation_claim` row cascades.

With the flag off (the default until the owner enables WP22 autopurge), the job
counts and audits these row sets and changes nothing.

Also by the retention job (BE-4, same flag):

- **Audit rows** older than `UBYHOST_AUDIT_RETENTION_DAYS` (3 years), except
  `legal_accepted` — that is acceptance evidence, kept for the life of the
  account plus three years.
- **Resolved alerts** older than `UBYHOST_ALERT_RETENTION_DAYS` (12 months).
  Unresolved alerts are never deleted by time.
- **`rate_limit_event`** rows older than `UBYHOST_RATE_LIMIT_RETENTION_HOURS`
  (24 h), on a global run only (the table has no owner).

## Backup and restore

The scripts are documented in
[deploy/lightsail/README.md](../deploy/lightsail/README.md). What they do not
tell you:

- **Backups are encrypted in production (OPS-1).** `App/scripts/backup_data.sh`
  snapshots SQLite, tars `ubyhost.db` together with `secret_key` and
  `initial_admin_credentials`, encrypts the tarball to the public recipient in
  `UBYHOST_BACKUP_AGE_RECIPIENT`, then deletes the plaintext tar and files from
  the snapshot. A production run with **no recipient fails closed** and writes
  nothing. Outside production, or with no recipient, the plaintext layout is
  kept so local development still works.
- **Key custody.** Generate one `age` identity offline (`age-keygen -o
  ubyhost-backup.agekey`). Put the public `age1...` recipient in `.env` and keep
  the private identity in the owner's password manager plus one offline copy —
  never on the server and never inside a snapshot. Whoever holds the identity
  can read every backup; if it is lost, every encrypted backup is unreadable. The private identity (`AGE-SECRET-KEY-1...`) lives in the owner's password manager plus one offline copy, never in `.env` and never on the server; the restore drill proves it works.
- **Back up `data/secret_key` (or the `.env` holding `UBYHOST_SECRET_KEY`)
  together with the database.** A database restored without its key needs every
  UbyPort password re-entered and every TOTP secret re-enrolled — see above.
- **Retention is by time, not count.** `UBYHOST_BACKUP_RETENTION_DAYS` is the
  local window (code default 30; **production sets 7**); snapshots older than it
  are removed on each run, and the newest snapshot is always kept even if it is
  older than the window. Off-site copies are kept 30 days: an S3 bucket
  lifecycle rule expires them (`backup-s3.sh` never deletes), and
  `backup-gdrive.sh` deletes Drive copies older than 30 days.
- **`restore.sh` reads encrypted snapshots with the host identity.** Pass
  `AGE_IDENTITY_FILE=/path/on/host/to/ubyhost-backup.agekey` (never inside the
  volume); the script pulls the `.age` file out of the container, decrypts on
  the host, installs the database (and key) into the volume as uid 10001, and
  removes the host-side plaintext. Legacy plaintext snapshots still restore.
- **Passport images are not in the database.** They are files under the data
  directory and need to be in scope separately, or accepted as lost. Since they
  are short-lived by design, losing them is usually the right trade.
- **Also outside the database backup:** Caddy's certificates, the `.env`
  itself, and the mock service's state file.
- **Verify a restore before trusting it.** `sqlite3 ubyhost.db 'PRAGMA
  integrity_check;'` then start the app against a copy and check that the
  submissions list renders and one Doručenka downloads. A truncated WAL
  restore can look fine until a blob is read. Do a full restore test at least
  **quarterly**: decrypt a recent snapshot with the offline identity, check the
  integrity, start against it, and open one stay and one Doručenka.
- **The last run is recorded** in `$BACKUP_ROOT/.last_success.json` (mode 0600):
  `at`, `encrypted`, `bytes`, `retention_days`. Nothing in the app reads it yet
  (GDPR plan FE-3); monitor backups with `UBYHOST_BACKUP_PING_URL`.
- **Litestream is retired (2026-11-07).** The database is PostgreSQL; recovery is the pg_dump in the age-encrypted snapshot (daily and before each deploy), the daily Drive copy and the daily S3 copy. The old SQLite replica in S3 is kept untouched as an archive until the owner deletes it.

- **PostgreSQL dump (0464).** `backup.sh` writes `ubyhost-pg.dump.age` (`pg_dump -Fc`, age-encrypted, never plaintext) into the newest snapshot folder when the `postgres` service runs. Restore with `pg-restore.sh <stamp>`; the rehearsal (`pg-cutover.sh rehearse`) dumps, restores into `ubyhost_restoretest` and verifies it against SQLite.

### Rollback image + env pinning and post-restore UbyPort reconciliation

- **Pin the image and `.env` together.** A Git tag preserves source only. Before
  any risky cut, record the deployed commit SHA (`.deployed-sha`), the GHCR image
  tag `ghcr.io/jsfpechar-ops/jsfpecharoperations-go:<sha>`, and an encrypted
  off-host copy of `/opt/ubyhost/deploy/lightsail/.env`. `scripts/rollback-prod.sh`
  sources the **current** `.env` and does not roll it back, nor destructive
  migrations. An `.env` change that breaks the previous binary's startup checks
  (`validateJobConfig`, `scheduler.Setup`) therefore breaks rollback too. Roll
  `.env` back in lockstep, or avoid the break with expand/contract releases.
- **Post-restore UbyPort reconciliation.** Restoring a Postgres dump taken before
  recent production UbyPort filings rolls back local `submission` and `guest`
  rows, while the police register still holds those accepted filings. Before you
  re-enable `UBYHOST_UBYPORT_ENV=prod` or live `submit` after a restore:
  1. Keep `UBYHOST_UBYPORT_ENV=test`, or set `UBYHOST_ENABLE_SCHEDULER=0`.
  2. Inspect the archived Doručenka PDFs, logs and police records for any stay filed after the backup timestamp.
  3. Mark already-accepted guests as manually filed. Never resend an accepted batch.
  4. Only then restore `UBYHOST_UBYPORT_ENV=prod`.

### Proofs before the SQLite rollback path ends (plan S10)

[Plan sqlite-retirement](plans/sqlite-retirement.md) steps S11 and S12 (remove the SQLite rollback path, then the SQLite file) wait until every row below says Done, and none is older than 30 days. All are owner steps. When one is done, write in the orchestrator chat the proof letter, the date and the last lines the commands printed; the orchestrator writes `Done` and the date in the last column and one `[ops]` line in `docs/context/decisions.md`.

| Proof | Steps | Recorded |
|---|---|---|
| (a) one `.age` backup decrypts with the owner's key (never done before) | A | not yet |
| (b) a fresh dump restores into a scratch database on staging, row counts equal production's | B | not yet |
| (c) the Drive copy runs daily (daily since 2026-11-13) and the S3 copy is current | C | not yet |
| (d) one age-encrypted copy of the last SQLite file is kept offline until plan decision 5 says delete | A, step 8 | not yet |

**A. Decrypt test, on your own computer (never on a server).**
1. In the browser, open Google Drive, folder `UbyHost-backups`, then the newest folder (its name is a date and time such as `20261114T030000Z`).
2. Download `ubyhost-pg.dump.age` and `ubyhost-backup.tar.age` into a new empty folder `Downloads/ubyhost-proof`.
3. In your password manager, copy the backup key (the line that starts `AGE-SECRET-KEY-1`). Save it as a plain text file `ubyhost-backup.agekey` in the same folder.
4. Open Terminal and type `cd ~/Downloads/ubyhost-proof`, then Enter.
5. Type `age --decrypt --identity ubyhost-backup.agekey ubyhost-pg.dump.age | wc -c`, then Enter. Expected: one number above 10000 and no line that starts with `age:`. Nothing is saved.
6. Type `age --decrypt --identity ubyhost-backup.agekey ubyhost-backup.tar.age | tar -t`, then Enter. Expected: file names only, among them `ubyhost.db` and `secret_key`.
7. If you do part B today, keep `ubyhost-backup.agekey` until B11. Otherwise delete it now and empty the bin.
8. Copy `ubyhost-backup.tar.age` (the last SQLite file and the secret key, encrypted) to a USB stick or disk that is not synced to any cloud. Write the date on it. That is proof (d).

**B. Restore drill on staging.** Needs `pg-schema-dump.sh` on both servers (after the PR of brief 1473 is deployed). Guest data stays only in the scratch database, which the app never uses, and step 11 deletes it.
1. In the Lightsail console, open the production instance, click **Connect using SSH**.
2. Run `cd /opt/ubyhost/deploy/lightsail && ./scripts/backup.sh 2>&1 | tail -3`. Expected: a line `PostgreSQL dump bytes: ...`.
3. Right after it, run `./scripts/pg-schema-dump.sh --counts > ~/counts-production.txt && wc -l ~/counts-production.txt`. Expected: about 70 lines.
4. Run `docker compose exec -T ubyhost sh -c 'cat "/data/backups/$(ls -1 /data/backups | sort | tail -1)/ubyhost-pg.dump.age"' > ~/ubyhost-pg.dump.age && ls -l ~/ubyhost-pg.dump.age`. The file is encrypted.
5. In the SSH window, click the gear (top right), **Download file**, and download `ubyhost-pg.dump.age` and then `counts-production.txt` (both in your home folder). Then run `rm ~/ubyhost-pg.dump.age ~/counts-production.txt`.
6. In the Lightsail console, open the staging instance, click **Connect using SSH**. With the gear, **Upload file**: `ubyhost-pg.dump.age`, `counts-production.txt` and `ubyhost-backup.agekey` (from A3).
7. Run `chmod 600 ~/ubyhost-backup.agekey && cd /opt/ubyhost/deploy/lightsail && docker compose exec -T postgres createdb -U ubyhost ubyhost_restoretest && echo CREATED`. Expected: `CREATED`. If it says the database already exists, run the first command of step 11 (`dropdb`), then this step again.
8. Run `age --decrypt --identity ~/ubyhost-backup.agekey ~/ubyhost-pg.dump.age | docker compose exec -T postgres pg_restore -U ubyhost -d ubyhost_restoretest --no-owner --no-privileges --single-transaction --exit-on-error; echo "exit: ${PIPESTATUS[*]}"`. Expected: `exit: 0 0`.
9. Run `./scripts/pg-schema-dump.sh --counts ubyhost_restoretest > ~/counts-restored.txt && diff ~/counts-production.txt ~/counts-restored.txt && echo COUNTS MATCH`. Expected: `COUNTS MATCH`.
10. If lines were printed instead, copy them into the orchestrator chat (they are table names and numbers only). Do not run the drill again until the orchestrator answers.
11. Clean up: `docker compose exec -T postgres dropdb -U ubyhost ubyhost_restoretest && shred -u ~/ubyhost-backup.agekey ~/ubyhost-pg.dump.age && rm ~/counts-production.txt ~/counts-restored.txt && echo CLEAN`. Expected: `CLEAN`. Then do A7 on your computer.

**C. Off-site copies, on production** (Connect using SSH, as in B1).
1. Run `crontab -l | grep -E 'backup-(s3|gdrive)\.sh'`. Expected: one line with `backup-s3.sh` and one with `backup-gdrive.sh`.
2. Run `tail -n 1 /var/log/ubyhost-gdrive.log /var/log/ubyhost-s3.log`. Expected: each ends with `Uploaded to ...` and a folder name with today's date (yesterday's before 04:00 UTC).
3. Run `rclone lsf gdrive:UbyHost-backups | tail -n 7`. Expected: one folder per day, the newest from today or yesterday.
4. Run `B=$(crontab -l | grep -o 'UBYHOST_S3_BUCKET=[^ ]*' | cut -d= -f2) && rclone lsf "s3:$B/UbyHost-backups" | tail -n 3`. Expected: the newest folder is from today or yesterday.

### Production schema dump (plan S4)

`./scripts/pg-schema-dump.sh` writes the production schema to a new file for the goose check (brief 1472). It only reads: its session is read-only and it runs `pg_dump --schema-only --no-owner --no-privileges`. The file holds table, column, index, constraint, trigger and function definitions, column defaults (short codes such as `'CZK'` or `'pending'`) and the CHECK rules; no rows, no row counts, no sequence values, no owners, no grants, no passwords. It also holds one random `\restrict` line (a pg_dump safety token, not a secret). The script deletes the file if it finds a data line in it.
1. On production (Connect using SSH, as in B1), run `cd /opt/ubyhost/deploy/lightsail && ./scripts/pg-schema-dump.sh ~/ubyhost-schema-$(date -u +%Y%m%d).sql`. Expected: `Wrote ...: N tables, N lines`, a `sha256` line and `COMMENT ON lines: 0 (0 expected)`. If that number is not 0, do not hand the file over; tell the orchestrator.
2. With the gear, **Download file** `ubyhost-schema-<date>.sql` from your home folder, then run `rm ~/ubyhost-schema-*.sql`.
3. Attach the file in the orchestrator chat with the `sha256` line. It may be shared; it holds no guest data.

### App database role (K-S11)

Owner runbook, once. Until step 3 the app keeps connecting as `ubyhost`; the full checks and rollback are in PR 1206.
1. Run `./scripts/backup.sh` and confirm it finishes with no error line.
2. Run `./scripts/pg-app-role.sh apply`. Expect `rolsuper f`, `rolcreatedb f`, `rolcreaterole f`, `rolcanlogin t`, `objects_not_owned_by_app` 0, and two `PASS` lines.
3. Run `cp -p .env .env.before-1206`, then in `.env` change only `ubyhost@` to `ubyhost_app@` in `UBYHOST_DATABASE_URL`.
4. Run `docker compose up -d`, check `/healthz`, and check the worker and `ubyhost-go` logs for `permission denied`.
5. To roll back, run `cp -p .env.before-1206 .env` and then `docker compose up -d`.
6. After any restore or cutover, run `pg-app-role.sh apply` again. On a new cluster, run it before `pg-restore.sh`. The `--no-owner` restore drill is unaffected.

### WAL-G continuous archiving and point-in-time recovery

The daily age-encrypted `pg_dump` (above) stays the primary backup. WAL-G adds point-in-time recovery for the last 7 days; at most about 5 minutes of writes can be lost (`archive_timeout=300`). Downtime is acceptable here; losing data is not. Postgres keeps its pinned Alpine image and has no network: `archive_command` copies each finished WAL file durably into the `ubyhost-walspool` volume, and the `walg` container (profile `walg`, Debian Postgres 16 image with WAL-G) uploads it to S3 and deletes the local copy only after the upload succeeded (briefs 1022, 1023). The daily base backup runs in `walg` through the Postgres socket and a read-only data mount.

- **Cost.** About USD 0.05 a month in PUT requests plus a few cents of storage. WAL-G does not read back in normal running and `walg-check.sh` never calls S3. Check Cost Explorer after 7 days; expect under USD 1 a month.
- **Retention.** 7 days: `wal-g delete retain FULL 7 --confirm` after each daily base backup, plus an S3 lifecycle rule at 10 days (see the RETENTION table row).
- **Encryption and key custody.** WAL-G encrypts on the server before upload with `WALG_LIBSODIUM_KEY` (32 random bytes as 64 hex characters, `openssl rand -hex 32`). It is a different key from the age identity. Keep it in the password manager plus one offline copy; it is also in `.env.walg` on the server (mode 600, owner ubuntu). Never in the repo or a chat. Whoever holds it and the S3 keys can read the archives; if it is lost, every archive is unreadable and only the pg_dump backups remain. Without the key both WAL-G scripts refuse to push: `walg-ship.sh` ships nothing (finished WAL waits in the spool and `walg-check.sh` alerts) and `walg-backup.sh` exits 1 before the base backup.
- **Alarms.** `walg-check.sh` (cron every 10 minutes) fails when `walg` is not running, the last archive is older than 30 minutes, `failed_count` rises, a file sits in the spool longer than 30 minutes, the spool is over 2 GB or `pg_wal` is over 5 GB. It pings `UBYHOST_WALG_PING_URL` only when healthy; `walg-backup.sh` pings `UBYHOST_WALG_BACKUP_PING_URL` only after a good base backup. A missing ping is the alarm. On an alarm: `./scripts/walg-check.sh`, then `docker compose logs --tail 50 walg` and `docker compose logs --tail 50 postgres`. With no database writes for 30 minutes no WAL is archived: a false alarm; raise `WALG_MAX_ARCHIVE_AGE_S` in `.env` if it repeats. **Never delete files from `pg_wal` by hand.**

#### Owner rollout (once; in a quiet hour; about 60 minutes)

Order matters: AWS, key and `.env.walg` come before the deploy; the drills come before you rely on it.

AWS (about 15 minutes):

1. Sign in to the AWS console. Top right, choose region **Europe (Frankfurt) eu-central-1**.
2. Open **S3**, click **Create bucket**. Name: `ubyhost-wal-` plus 8 random lowercase letters (no account id in the name). Keep **Block all public access** ticked, **Versioning** off, default encryption SSE-S3. Click **Create bucket**. Use a separate bucket from the pg_dump copies, so the rule below cannot touch them. Write the name in the password manager, not in the repo.
3. Open the new bucket, tab **Management**, **Create lifecycle rule**. Name `expire-wal`. Scope: **Apply to all objects in the bucket**, tick the confirmation box. Actions: tick **Expire current versions of objects** with **Days after object creation: 10**, and tick **Delete expired object delete markers or incomplete multipart uploads**, then **Delete incomplete multipart uploads**, **Number of days: 1**. Click **Create rule**.
4. Open **IAM**, **Policies**, **Create policy**, tab **JSON**, paste this (replace every `BUCKET` in the JSON, three places, with your bucket name; a missed one makes AWS answer AccessDenied on ListBucket), click **Next**, name it `ubyhost-walg`, click **Create policy**:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListOnlyThePrefix",
      "Effect": "Allow",
      "Action": ["s3:ListBucket"],
      "Resource": "arn:aws:s3:::BUCKET",
      "Condition": {"StringLike": {"s3:prefix": ["postgres-wal", "postgres-wal/*"]}}
    },
    {
      "Sid": "ObjectsUnderThePrefix",
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::BUCKET/postgres-wal/*"
    },
    {
      "Sid": "Location",
      "Effect": "Allow",
      "Action": ["s3:GetBucketLocation"],
      "Resource": "arn:aws:s3:::BUCKET"
    }
  ]
}
```

5. **IAM**, **Users**, **Create user**, name `ubyhost-walg`, no console access, **Attach policies directly**: tick `ubyhost-walg`, **Create user**. Open the user, tab **Security credentials**, **Create access key**, choose **Application running outside AWS**, copy both values into the password manager (the secret is shown once).

Key and dead-man checks (about 5 minutes):

6. On your laptop: `openssl rand -hex 32`. Save the 64 characters in the password manager and in your offline copy now.
7. In your dead-man service (healthchecks.io) create two new checks: `ubyhost-walg-check` (period 10 minutes, grace 30 minutes) and `ubyhost-walg-backup` (period 1 day, grace 2 hours). Copy both ping URLs.

Server, before the deploy (about 15 minutes; `cd /opt/ubyhost/deploy/lightsail` first):

8. Make sure 1022 and 1023 are merged and pulled: `git log --oneline -3`.
9. Create the secrets file: `sudo touch .env.walg && sudo chown ubuntu:ubuntu .env.walg && sudo chmod 600 .env.walg && sudo nano .env.walg`, paste this, fill in the four values, save (Ctrl+O, Enter, Ctrl+X):

```
WALG_S3_PREFIX=s3://BUCKET/postgres-wal
AWS_REGION=eu-central-1
AWS_ACCESS_KEY_ID=<from step 5>
AWS_SECRET_ACCESS_KEY=<from step 5>
WALG_COMPRESSION_METHOD=zstd
WALG_LIBSODIUM_KEY=<from step 6>
WALG_LIBSODIUM_KEY_TRANSFORM=hex
WALG_UPLOAD_CONCURRENCY=1
PGHOST=/var/run/postgresql
PGUSER=ubyhost
PGDATABASE=ubyhost
```

   `.env.*` is git-ignored. The owner must be `ubuntu`: Docker Compose runs as that user and fails with `open .env.walg: permission denied` on a root-owned file. Check: `ls -l .env.walg` shows `-rw------- 1 ubuntu ubuntu`. `WALG_S3_PREFIX` is the full URL `s3://BUCKET/postgres-wal` with your real bucket name; the bucket name alone fails with `missing url scheme`.
10. Create the spool volume owned by the postgres user (uid 70) of the production image: `docker volume create ubyhost-walspool && docker run --rm --network none --user root -v ubyhost-walspool:/walspool postgres:16-alpine@sha256:0cefaabd882e42bcb2a2f3dc56d3ce4770560ba62fd7f197f1a2e008fd5731ab sh -c 'chown 70:70 /walspool && chmod 700 /walspool && sync /walspool && ls -ldn /walspool'`. Expected: a line starting `drwx------` with `70 70`. Compose later warns that this volume "already exists but was not created by Docker Compose": harmless. (If `sync /walspool` errors here, stop and tell the orchestrator: the `archive_command` needs it.)
11. Edit `.env` (`sudo nano .env`): add `UBYHOST_PG_ARCHIVE=on`, `UBYHOST_WALG_PING_URL=<check URL>` and `UBYHOST_WALG_BACKUP_PING_URL=<backup URL>` from step 7. If a `COMPOSE_PROFILES=` line exists, replace the word `litestream` with `walg` and keep every other profile (for example `litestream,monitoring,go` becomes `monitoring,go,walg`; dropping `go` would switch off a service); if there is no such line, add `COMPOSE_PROFILES=walg`. Save.
12. Build the sidecar and test the S3 keys before anything changes in Postgres: `docker compose build walg 2>&1 | tail -5`, then `docker compose run --rm --no-deps walg wal-g backup-list 2>&1 | tail -5`. Expected: no error, a message that no backups were found. An `AccessDenied` or `NoSuchBucket` error: fix `.env.walg` and repeat; do not deploy.
13. Deploy: `./scripts/deploy.sh 2>&1 | tail -30`. It takes the mandatory pre-deploy pg_dump first (the output shows "Mandatory pre-deploy backup" and a stamp: write the stamp down). Postgres restarts once, because `archive_mode` only changes on restart; the app is unavailable for well under a minute.

Verify (about 10 minutes):

14. Wait 10 minutes, then `docker compose exec -T postgres psql -U ubyhost -d ubyhost -c "SELECT archived_count, failed_count, last_archived_time FROM pg_stat_archiver;"`. Expected: `archived_count` above 0 and `failed_count` 0. Then `docker compose logs --tail 20 walg` (no errors; an error with "read-only file system" or "libsodium": run the rollback below and tell the orchestrator) and `docker compose exec -T postgres ls /walspool` (empty or one or two files).
15. First base backup by hand: `./scripts/walg-backup.sh 2>&1 | tail -10`, then `docker compose exec -T walg wal-g backup-list`. Expected: one backup.
16. First create the two log files, or cron silently skips the commands because it cannot open the redirect file: `sudo touch /var/log/ubyhost-walg-backup.log /var/log/ubyhost-walg-check.log && sudo chown ubuntu:ubuntu /var/log/ubyhost-walg-backup.log /var/log/ubyhost-walg-check.log`. Then add the two cron lines from [LIGHTSAIL](LIGHTSAIL.md) (WAL-G point-in-time recovery), then `./scripts/walg-check.sh`. Expected: `walg-check ok`, and the healthchecks.io check turns green.
17. Do drill 1 and, at least 20 minutes after step 15, drill 2 below. **Do not rely on WAL-G until drill 2 has passed once.** Write the date and result of each drill in the password manager note.

#### Shared step: the row-count query (both drills)

Run once per drill session, from `/opt/ubyhost/deploy/lightsail`. It writes a query file and the production counts, one line per table: `table rows`.

```
cat > /dev/shm/counts.sql <<'SQL'
SELECT c.relname, (xpath('/row/n/text()', query_to_xml(format('SELECT count(*) AS n FROM %I.%I', n.nspname, c.relname), false, true, '')))[1]::text
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND n.nspname = 'public' ORDER BY 1;
SQL
docker compose exec -T postgres psql -U ubyhost -d ubyhost -At -F ' ' < /dev/shm/counts.sql | LC_ALL=C sort > /dev/shm/counts-prod.txt
wc -l /dev/shm/counts-prod.txt
```

Compare a drill's counts file (`/dev/shm/counts-drill.txt`) with production:

```
LC_ALL=C join -v 1 /dev/shm/counts-prod.txt /dev/shm/counts-drill.txt
LC_ALL=C join /dev/shm/counts-prod.txt /dev/shm/counts-drill.txt > /dev/shm/counts-both.txt
awk '$2 > 0 && $3 == 0 {print "EMPTY IN RESTORE:", $1; bad=1} END {exit bad}' /dev/shm/counts-both.txt && echo "counts ok"
cat /dev/shm/counts-both.txt
```

Pass: the first command prints nothing (no table is missing), the third prints `counts ok`, and each line (`table production restored`) shows close numbers, in particular for `user_account`, `legal_entity`, `apartment`, `reservation`, `guest` and `submission` (the tables `deploy.sh` counts). Differences are only the writes and retention deletions since the restore point.

#### Drill 1: restore the daily pg_dump (mandatory; quarterly, and after any backup change)

This is the only test of the primary backup. Production is not touched: the dump is restored into a throwaway container with the production image and no network. The age identity is needed for this drill only; it stays in memory (`/dev/shm`) and is shredded at the end.

```
cd /opt/ubyhost/deploy/lightsail
STAMP="$(docker compose exec -T ubyhost sh -c 'ls -1 /data/backups | sort -r | sed -n 1p' | tr -d '\r')"; echo "$STAMP"
docker cp "$(docker compose ps -q ubyhost)":/data/backups/"$STAMP"/ubyhost-pg.dump.age /dev/shm/drill.dump.age
ls -l /dev/shm/drill.dump.age
(umask 077; cat > /dev/shm/drill.agekey)
```

After the last line, paste the private age identity from the password manager (the `AGE-SECRET-KEY-1...` line), press Enter, then Ctrl+D. Then:

```
docker run -d --name pgdump-drill --network none -e POSTGRES_USER=ubyhost -e POSTGRES_DB=ubyhost -e POSTGRES_HOST_AUTH_METHOD=trust postgres:16-alpine@sha256:0cefaabd882e42bcb2a2f3dc56d3ce4770560ba62fd7f197f1a2e008fd5731ab
until docker logs pgdump-drill 2>&1 | grep -q 'PostgreSQL init process complete'; do sleep 2; done; sleep 5
docker exec pgdump-drill pg_isready -U ubyhost -d ubyhost
set -o pipefail; age -d -i /dev/shm/drill.agekey /dev/shm/drill.dump.age | docker exec -i pgdump-drill pg_restore -U ubyhost -d ubyhost --no-owner --exit-on-error --single-transaction && echo "restore ok"
docker exec -i pgdump-drill psql -U ubyhost -d ubyhost -At -F ' ' < /dev/shm/counts.sql | LC_ALL=C sort > /dev/shm/counts-drill.txt
```

Pass: `pg_isready` says "accepting connections", the restore prints `restore ok` and the row-count comparison above passes (the dump is from the night, so production may have a few more rows). Clean up, always, also after a failure:

```
docker rm -f pgdump-drill; shred -u /dev/shm/drill.agekey; rm -f /dev/shm/drill.dump.age /dev/shm/counts-drill.txt /dev/shm/counts-both.txt
```

If decryption fails, the identity does not match `UBYHOST_BACKUP_AGE_RECIPIENT`: stop and treat every encrypted backup as unreadable until fixed (OPERATIONS, key custody above).

#### Drill 2: point-in-time restore from WAL-G (mandatory once; then quarterly with drill 1)

Restores into a scratch volume with the `walg` image, which has network and WAL-G; production is not touched. The target is 15 minutes ago, so a base backup must have finished before that (`docker compose exec -T walg wal-g backup-list --detail`).

```
cd /opt/ubyhost/deploy/lightsail
TARGET="$(date -u -d '15 minutes ago' '+%Y-%m-%d %H:%M:%S+00')"; echo "$TARGET"
docker rm -f walg-drill-pg 2>/dev/null; docker volume rm walg-drill 2>/dev/null
docker volume create walg-drill
docker run --rm --user root --env-file .env.walg -v walg-drill:/restore ubyhost-walg:local wal-g backup-fetch /restore LATEST
cat > /dev/shm/walg-recovery.conf <<EOF
restore_command = 'wal-g wal-fetch %f %p'
recovery_target_time = '${TARGET}'
recovery_target_action = 'promote'
EOF
docker run --rm --user root -v walg-drill:/restore -v /dev/shm/walg-recovery.conf:/r.conf:ro ubyhost-walg:local \
  sh -c 'cat /r.conf >> /restore/postgresql.auto.conf && touch /restore/recovery.signal && chown -R postgres:postgres /restore && chmod 700 /restore'
docker run -d --name walg-drill-pg --env-file .env.walg -v walg-drill:/var/lib/postgresql/data ubyhost-walg:local \
  postgres -c listen_addresses= -c archive_mode=off
for i in $(seq 1 60); do docker exec walg-drill-pg psql -U ubyhost -d ubyhost -Atc 'SELECT pg_is_in_recovery()' 2>/dev/null | grep -qx f && break; sleep 10; done
docker logs walg-drill-pg 2>&1 | grep -E 'recovery stopping|database system is ready|FATAL' | tail -5
docker exec walg-drill-pg psql -U ubyhost -d ubyhost -Atc "SELECT pg_is_in_recovery(), pg_last_xact_replay_timestamp(), datcollate FROM pg_database WHERE datname = 'ubyhost';"
docker exec -i walg-drill-pg psql -U ubyhost -d ubyhost -At -F ' ' < /dev/shm/counts.sql | LC_ALL=C sort > /dev/shm/counts-drill.txt
```

Pass: the log shows `recovery stopping before commit ... time ...` and `database system is ready to accept connections`; the query shows `f`, a replay time just before `TARGET` (within a few minutes), and the database locale; the row-count comparison above passes (counts as of 15 minutes ago). A `FATAL` such as "recovery ended before configured recovery target was reached" means WAL is missing in S3: WAL-G is not usable; tell the orchestrator. "database locale is incompatible with operating system" also goes to the orchestrator. Clean up, always:

```
docker rm -f walg-drill-pg; docker volume rm walg-drill; rm -f /dev/shm/walg-recovery.conf /dev/shm/counts-*.txt /dev/shm/counts.sql
```

#### Real point-in-time restore (only with the owner's decision)

The production data directory is never replaced by hand. Recover in the scratch container, then load the result into production as a pg_dump through the tested `pg-restore.sh` path. The app is down for a few minutes during `pg-restore.sh`.

1. Choose `TARGET` in UTC, a minute before the bad change. `./scripts/backup.sh` first: it saves today's state, so this restore can be undone with `pg-restore.sh <that stamp>`.
2. Run drill 2 with `TARGET="YYYY-MM-DD HH:MM:SS+00"` (your time) instead of "15 minutes ago", and stop before its clean-up. Check its pass conditions.
3. Put the age identity into `/dev/shm/drill.agekey` as in drill 1. Then:

```
set -o pipefail
RECIPIENT="$(grep '^UBYHOST_BACKUP_AGE_RECIPIENT=' .env | cut -d= -f2-)"
PITR_STAMP="$(date -u +%Y%m%dT%H%M%SZ)-9"; echo "$PITR_STAMP"
docker exec walg-drill-pg pg_dump -U ubyhost -Fc ubyhost | age -r "$RECIPIENT" \
  | docker compose exec -T ubyhost sh -c "mkdir -p /data/backups/$PITR_STAMP && cat > /data/backups/$PITR_STAMP/ubyhost-pg.dump.age" && echo "export ok"
AGE_IDENTITY_FILE=/dev/shm/drill.agekey ./scripts/pg-restore.sh "$PITR_STAMP"
```

4. Sign in, open one stay. Then run the retention job once before guests use the site, because the restore brought back data erased after `TARGET` (see "Retention and what is actually deleted").
5. Clean up as in drill 2, and `shred -u /dev/shm/drill.agekey`.

#### Rollback (if the deploy or archiving misbehaves)

The production Postgres image and data directory are unchanged by WAL-G, so rollback is configuration only:

1. `cd /opt/ubyhost/deploy/lightsail && docker compose stop walg && docker compose rm -f walg`.
2. In `.env` set `UBYHOST_PG_ARCHIVE=off` and remove `walg` from `COMPOSE_PROFILES` (`sudo nano .env`).
3. `docker compose up -d postgres` (one short restart, archiving off). Check `docker compose ps`: postgres `healthy`, app up.
4. Remove the two WAL-G cron lines: `crontab -e`, delete the lines with `walg-`, save. Pause the two healthchecks.io checks.
5. If Postgres does not come up: `docker compose logs --tail 50 postgres`, then put the age identity into `/dev/shm/drill.agekey` as in drill 1 and restore the pre-deploy dump: `AGE_IDENTITY_FILE=/dev/shm/drill.agekey ./scripts/pg-restore.sh <stamp from step 13>`.
6. Files left in the spool are copies; after the rollback they may be deleted with `docker volume rm ubyhost-walspool` (only once `UBYHOST_PG_ARCHIVE=off` is live). Never delete files from `pg_wal` by hand.
7. If you stop using WAL-G: delete the IAM access key in the console. The S3 objects expire by lifecycle within 10 days.

### Purging pre-OPS-1 plaintext backups (operator, one-time)

Before OPS-1, every snapshot carried the database **and** the key in the clear.
Encrypting new backups does not remove the old ones. Work through this once and
record the date in [docs/vendors/README.md](vendors/README.md):

- [ ] **Server volume** — confirm no pre-OPS-1 folder under `/data/backups`
  survives (the new retention window deletes old folders, but check by hand).
- [ ] **Google Drive** — in `UbyHost-backups`, delete every folder that holds a
  `ubyhost.db` or `secret_key` rather than a `ubyhost-backup.tar.age`.
- [ ] **S3** — delete every object in the bucket that is not a `*.age`.
- [ ] **Operator machines** — delete any downloaded `ubyhost.db` or `secret_key`
  from laptops and external disks.
- [ ] Record the result in the vendor evidence file.

## Logs

The app writes **one PII-free access line per request** (OPS-3), from the
`ubyhost.access` logger:

    method=GET route=/l/{token} status=200 ms=42

Background requests get one extra field at the end of the line:
`... lock_ms=0 kind=prefetch` (link prefetch: header `X-Sec-Purpose` or
`Sec-Purpose` contains `prefetch`) or `... lock_ms=0 kind=poll` (header
`X-Uby-Background: 1`, sent by the cleaning calendar's timer and focus
refresh). Prefetch wins if both are present. A human request has no `kind=`
and its line is unchanged. The Havel panel is user-driven and is not tagged.

- **`route` is the matched route template**, e.g. `/l/{token}` or
  `/<unmatched>`. The raw path, query string, client IP, user agent and headers
  are never logged, so a guest permalink token or an e-mail address cannot end
  up in a log line.
- `/static/*` and `/healthz` are skipped.
- **Grafana (Loki) queries**, container `ubyhost-ubyhost-1`:
  - Real feature usage (7 days):
    `sum by (method, route) (count_over_time({container="ubyhost-ubyhost-1"} |= "method=" != "kind=" != "route=/metrics" != "route=/sw.js" != "route=/manifest.webmanifest" != "route=<unmatched>" | regexp `method=(?P<method>[A-Z]+) route=(?P<route>\S+)` [7d]))`
  - Background share (7 days):
    `sum by (kind) (count_over_time({container="ubyhost-ubyhost-1"} |= "kind=" | regexp `kind=(?P<kind>\w+)` [7d]))`
  - Signup funnel: the first query, filtered to `route=/signup ` and compared for GET against POST.
- uvicorn's own access log is disabled in the production image
  (`--no-access-log` in the `Dockerfile`), because it would print the raw
  request line. `UBYHOST_ACCESS_LOG=0` switches the app line off as well.
- Caddy access logging is intentionally **off** (see
  `deploy/lightsail/caddy/Caddyfile.cloudflare`).
- **Rotation** is configured on both Compose services: the Docker `json-file`
  driver keeps 5 files of 10 MB each (≈50 MB per service). Rotated lines are
  gone for good — if an incident needs them, capture logs before they age out
  with `./scripts/logs.sh` and store them with the incident record (LD-5).
- Cloudflare's edge logs are separate and are not controlled here; see
  `docs/CLOUDFLARE.md`.
