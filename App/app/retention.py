"""Scheduled retention: everything the retention schedule says may no longer be held.

BE-2 builds the job; BE-3 adds the reservation/claim/contact minimisation steps.
It is **dry-run by default** (Rule 7): in dry-run it computes exactly the row
set it would delete or null, audits the counts, and changes nothing. Deletion
starts only when ``UBYHOST_RETENTION_AUTOPURGE=1``, which the owner sets once
they accept the published retention policy (WP22 / G-D4).

Never logs personal data (Rule 8): counts and ids only.
"""
from __future__ import annotations

import json
import logging
import time
from datetime import date, datetime, timedelta, timezone
from typing import Any, Dict, List, Optional

from . import alerts, config, db, housebook, invoices, mail_notify, passport_photos, welcome_back

log = logging.getLogger(__name__)

# G-D5: null the claim e-mail / reservation e-mail / phone fragment this long
# after the stay's end date.
CLAIM_EMAIL_GRACE_DAYS = 30
# G-D6: null the submitter IP this long after the guest's stay end (a disputes
# evidence window), counsel to confirm.
SUBMITTER_IP_GRACE_DAYS = 90

_OWNER_SCOPE = "(? IS NULL OR a.owner_user_id = ?)"


# signup_selection_json: advisory plan/interval/property forecast/TTLock choices.
# Needed to resume verified signup on another device; removed with the account,
# including the existing seven-day purge of unverified signups. No ad identifiers.

# job.error: exception class and message (300 chars max), may name an address;
# purged with the row 7 days after done/dead (jobqueue.purge).

# 0421: payment_request.guest_email / guest_note are the guest's address a
# request was sent to and the host's short note. Kept while the request is
# useful (paid/expired requests are the host's money trail); deleted with the
# workspace. Never used for anything but sending that one request.
# 0430-0434: property_page/property_slug hold the host's own content and
# public names (no personal data); booking_hold holds dates only; a page
# booking request lands in payment_request (covered above: guest e-mail).
# 0814: site_booking.guest_name / guest_email are the booker's name and
# address from the booking site. Kept with the booking (the host's money and
# accommodation record; the invoice repeats them); deleted with the apartment
# or the workspace by the foreign-key cascade. Used only for that booking's
# confirmation, invoice and cancellation mails.

# 0996: site_booking.pay_method / request_expires_at hold no personal data.
# A direct request (status requested/expired) keeps the same name and e-mail
# under the 0814 rule above.
# 0421: stripe_account holds no personal data beyond the owner reference; it
# mirrors onboarding status (no keys, no documents) and is deleted with the workspace.

# export_artifact (workspace_export): temporary async workspace export ZIP on
# disk ($UBYHOST_DATA_DIR/exports/) and its metadata row. 24h TTL (expires_at =
# completed_at + 24h, purged by export_artifact_cleanup); purged immediately
# on workspace deletion (ON DELETE CASCADE + file removal).


def _scalar(sql: str, params: tuple = ()) -> int:
    row = db.query_one(sql, params)
    return int(row["n"]) if row and row["n"] is not None else 0


def _run_guest_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    if dry_run:
        return len(housebook.expired_guest_ids(today, owner_user_id=owner_user_id))
    return housebook.purge_expired(today, owner_user_id=owner_user_id)


def _run_invoice_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    if dry_run:
        return len(invoices.expired_ids(today, owner_user_id=owner_user_id))
    return invoices.purge_expired(today, owner_user_id=owner_user_id)


def _platform_invoice_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Brief 0413: UbyHost's own invoices and bank payments, 10 years (§ 35 zákon 235/2004 Sb.).

    They are UbyHost's records, not a workspace's, so a one-workspace run skips them.
    """
    from . import billing_invoices

    if owner_user_id is not None:
        return 0
    if dry_run:
        return len(billing_invoices.expired_ids(today))
    return billing_invoices.purge_expired(today)


# ``reservation_claim.fee_*`` (brief 1078) hold an amount and timestamps, are not personal data and go with the claim row.
# ``reservation.lead_reduced_*`` (brief 1095) hold numbers and a timestamp, are not personal data and go with the reservation row.
def _claim_email_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Null ``reservation_claim.email`` once the stay is past the grace window."""
    cutoff = (today - timedelta(days=CLAIM_EMAIL_GRACE_DAYS)).isoformat()
    inner = (
        "SELECT r.id FROM reservation r JOIN apartment a ON a.id = r.apartment_id "
        f"WHERE {db.sqlite_date_expr('r.date_to')} < ? AND {_OWNER_SCOPE}"
    )
    params = (cutoff, owner_user_id, owner_user_id)
    where = f"email IS NOT NULL AND reservation_id IN ({inner})"
    count = _scalar(f"SELECT COUNT(*) AS n FROM reservation_claim WHERE {where}", params)
    if not dry_run and count:
        db.execute(
            f"UPDATE reservation_claim SET email = NULL, updated_at = ? WHERE {where}",
            (db.utcnow(), *params),
        )
    return count


def _reservation_contact_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Null ``reservation.guest_email`` and ``phone_last4`` past the same window."""
    cutoff = (today - timedelta(days=CLAIM_EMAIL_GRACE_DAYS)).isoformat()
    inner = "SELECT id FROM apartment a WHERE (? IS NULL OR a.owner_user_id = ?)"
    params = (cutoff, owner_user_id, owner_user_id)
    where = (
        "(guest_email IS NOT NULL OR phone_last4 IS NOT NULL) "
        f"AND {db.sqlite_date_expr('date_to')} < ? AND apartment_id IN ({inner})"
    )
    count = _scalar(f"SELECT COUNT(*) AS n FROM reservation WHERE {where}", params)
    if not dry_run and count:
        db.execute(
            "UPDATE reservation SET guest_email = NULL, phone_last4 = NULL, updated_at = ? "
            f"WHERE {where}",
            (db.utcnow(), *params),
        )
    return count


def _submitter_ip_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Null ``guest.filled_ip`` past the submitter-IP window (G-D6)."""
    cutoff = (today - timedelta(days=SUBMITTER_IP_GRACE_DAYS)).isoformat()
    inner = "SELECT r.id FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE " + _OWNER_SCOPE
    params = (cutoff, owner_user_id, owner_user_id)
    where = (
        "filled_ip IS NOT NULL AND "
        f"COALESCE({db.sqlite_date_expr('stay_to')}, (SELECT {db.sqlite_date_expr('date_to')} FROM reservation r2 "
        f"WHERE r2.id = guest.reservation_id)) < ? "
        f"AND reservation_id IN ({inner})"
    )
    count = _scalar(f"SELECT COUNT(*) AS n FROM guest WHERE {where}", params)
    if not dry_run and count:
        db.execute(f"UPDATE guest SET filled_ip = NULL WHERE {where}", params)
    return count


def _empty_reservation_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete reservations past the six-year cutoff that have no guest rows."""
    cutoff = housebook.retention_cutoff(today).isoformat()
    inner = "SELECT id FROM apartment a WHERE (? IS NULL OR a.owner_user_id = ?)"
    params = (cutoff, owner_user_id, owner_user_id)
    where = (
        f"{db.sqlite_date_expr('date_to')} < ? AND NOT EXISTS "
        "(SELECT 1 FROM guest g WHERE g.reservation_id = reservation.id) "
        f"AND apartment_id IN ({inner})"
    )
    count = _scalar(f"SELECT COUNT(*) AS n FROM reservation WHERE {where}", params)
    if not dry_run and count:
        db.execute(f"DELETE FROM reservation WHERE {where}", params)
    return count


def _stay_fee_records_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete sealed stay-fee periods and their adjustments past the guest rule.

    ``sent_message_id``, ``sent_at`` and ``paid_at`` on ``stay_fee_filing`` go
    with the filing row (host operational marks, same retention as the seal).

    The stay-fee book (§ 3g(4) zákon 565/1990 Sb.) has the same six years as
    the house book and the same 31 January deletion day. A period is a month
    (``YYYY-MM``) or a quarter (``YYYY-Qn``), so it ends inside the year in its
    key, and the guest cutoff is always a 1 January: a period is due when its
    year is before the cutoff year.
    """
    cutoff_year = f"{housebook.retention_cutoff(today).year:04d}"
    scope = "apartment_id IN (SELECT id FROM apartment a WHERE (? IS NULL OR a.owner_user_id = ?))"
    where = f"substr(period_key, 1, 4) < ? AND {scope}"
    params = (cutoff_year, owner_user_id, owner_user_id)
    adjustments = _scalar(f"SELECT COUNT(*) AS n FROM stay_fee_adjustment WHERE {where}", params)
    filings = _scalar(f"SELECT COUNT(*) AS n FROM stay_fee_filing WHERE {where}", params)
    if not dry_run and (adjustments or filings):
        with db.immediate() as cur:
            # Adjustments point at the filing they were sealed into.
            cur.execute(f"DELETE FROM stay_fee_adjustment WHERE {where}", params)
            cur.execute(f"DELETE FROM stay_fee_filing WHERE {where}", params)
    return adjustments + filings


def _days_ago_iso(days: int) -> str:
    return (
        (datetime.now(timezone.utc) - timedelta(days=days))
        .replace(microsecond=0)
        .isoformat()
    )


# 0947: ubyhost_device (cookie: account id and random id, 30 days, nothing stored server-side) needs no purge; it expires with the cookie and "log out of all devices" clears it.
# 1082: guest_form_draft (an unfinished guest form, encrypted) goes when the form is sent, else 7 days after its last change or the day after check-out, whichever comes first (guest_draft.purge in the 12-hour photo sweep, never a dry run; workspace deletion below).
# 1089: guest.signed_for_guest_id / signed_for_role / signed_for_at / signed_for_wording (the adult who signed for a guest under 15, their role and the wording version) are kept with the guest row and go with it (guest step, workspace deletion); removing the adult on the guest link clears them.
# 0396: apartment.leon_terms_* (the host's Leon terms acceptance) are kept while the property exists.
# 00030: havel_thread / havel_message / havel_action_proposal (Go-only Havel Copilot threads, DLP-scrubbed) expire after 30 days (proposals expire in 2 hours), support immediate host deletion, and cascade-delete on workspace deletion.
def _audit_retention_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete audit rows past the window, but never the acceptance evidence.

    ``legal_accepted`` rows are the BE-1 evidence and have their own rule
    (``_acceptance_retention_step``); the free-text ``login`` rows that used to
    carry the versions are ordinary audit rows and expire here. The door-code and
    Leon terms acceptances are evidence too and never expire here (0396).
    """
    cutoff = _days_ago_iso(config.AUDIT_RETENTION_DAYS)
    where = (
        "at < ? AND action NOT IN ('legal_accepted', 'door_code_terms_accepted', 'leon_terms_accepted',"
        " 'payments_terms_accepted') "
        "AND (? IS NULL OR owner_user_id = ?)"
    )
    params = (cutoff, owner_user_id, owner_user_id)
    count = _scalar(f"SELECT COUNT(*) AS n FROM audit WHERE {where}", params)
    if not dry_run and count:
        db.execute(f"DELETE FROM audit WHERE {where}", params)
    return count


def _alert_retention_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete alerts that were resolved longer ago than the window."""
    cutoff = _days_ago_iso(config.ALERT_RETENTION_DAYS)
    where = (
        "resolved_at IS NOT NULL AND resolved_at < ? "
        "AND (? IS NULL OR owner_user_id = ?)"
    )
    params = (cutoff, owner_user_id, owner_user_id)
    count = _scalar(f"SELECT COUNT(*) AS n FROM alert WHERE {where}", params)
    if not dry_run and count:
        db.execute(f"DELETE FROM alert WHERE {where}", params)
    return count


HAVEL_LIMIT_DAYS = 32  # rate_limit_event rows of the havel_* scopes (weekly and monthly caps)
HAVEL_GAP_DAYS = 90  # havel_gap: redacted questions Havel could not answer


def _rate_limit_retention_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete stale rate-limit events. Global only: the table has no owner."""
    if owner_user_id is not None:
        return 0
    cutoff = time.time() - config.RATE_LIMIT_RETENTION_HOURS * 3600
    # Havel's weekly and monthly caps count their own rows (0320): keep those a month.
    havel_cutoff = time.time() - HAVEL_LIMIT_DAYS * 86400
    count = _scalar(
        "SELECT COUNT(*) AS n FROM rate_limit_event WHERE at < ? "
        "AND (substr(scope, 1, 6) <> 'havel_' OR at < ?)",
        (cutoff, havel_cutoff),
    )
    if not dry_run and count:
        db.execute(
            "DELETE FROM rate_limit_event WHERE at < ? AND (substr(scope, 1, 6) <> 'havel_' OR at < ?)",
            (cutoff, havel_cutoff),
        )
    return count


def _havel_gap_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete Havel gap questions after 90 days. Global only: no owner, no user."""
    if owner_user_id is not None:
        return 0
    cutoff = (today - timedelta(days=HAVEL_GAP_DAYS)).isoformat()
    count = _scalar("SELECT COUNT(*) AS n FROM havel_gap WHERE created_at < ?", (cutoff,))
    if not dry_run and count:
        db.execute("DELETE FROM havel_gap WHERE created_at < ?", (cutoff,))
    return count


def _acceptance_retention_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete acceptance evidence only for long-inactive accounts (G-D7).

    There is no ``disabled_at`` column, so "inactive for three years" is read
    conservatively as a disabled account whose last login is also older than
    the window; a never-used account is left alone. Recorded in docs/archive/FOLLOWUPS.md.
    """
    cutoff = _days_ago_iso(config.AUDIT_RETENTION_DAYS)
    inner = (
        "SELECT id FROM user_account WHERE active = 0 "
        "AND last_login_at IS NOT NULL AND last_login_at < ?"
    )
    where = f"user_account_id IN ({inner}) AND (? IS NULL OR user_account_id = ?)"
    params = (cutoff, owner_user_id, owner_user_id)
    count = _scalar(f"SELECT COUNT(*) AS n FROM legal_acceptance WHERE {where}", params)
    if not dry_run and count:
        db.execute(f"DELETE FROM legal_acceptance WHERE {where}", params)
    return count


def _workspace_deletion_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Delete workspaces whose termination date has passed (BE-10, G-D11).

    Global only: a workspace cannot delete itself from the owner-scoped button.
    """
    if owner_user_id is not None:
        return 0
    if not dry_run:
        _workspace_deletion_reminders()
    rows = db.query(
        "SELECT id FROM user_account WHERE deletion_due_at IS NOT NULL AND deletion_due_at <= ?",
        (db.utcnow(),),
    )
    if dry_run or not rows:
        return len(rows)
    for row in rows:
        _delete_workspace(row["id"])
    return len(rows)


WORKSPACE_REMINDER_DAYS = 7


def _workspace_deletion_reminders() -> None:
    """Remind each workspace due within a week. The outbox key sends it once."""
    soon = (
        datetime.now(timezone.utc) + timedelta(days=WORKSPACE_REMINDER_DAYS)
    ).replace(microsecond=0).isoformat()
    rows = db.query(
        "SELECT id, deletion_due_at FROM user_account "
        "WHERE deletion_due_at IS NOT NULL AND deletion_due_at > ? AND deletion_due_at <= ?",
        (db.utcnow(), soon),
    )
    for row in rows:
        mail_notify.workspace_deletion(row["id"], row["deletion_due_at"], "week_before")


def _delete_workspace(owner_id: int) -> None:
    """Remove every row that belongs to one workspace, in dependency order.

    One transaction: a failure part-way used to leave the account and its
    entities behind with the guests already gone, and fail again every night.
    """
    apartments = "(SELECT id FROM apartment WHERE owner_user_id = ?)"
    entities = "(SELECT id FROM legal_entity WHERE owner_user_id = ?)"
    with db.immediate() as cur:
        # Read inside the lock so a guest saved a moment earlier keeps no photo.
        cur.execute(
            "SELECT g.id AS id FROM guest g JOIN reservation r ON r.id = g.reservation_id "
            "JOIN apartment a ON a.id = r.apartment_id WHERE a.owner_user_id = ?",
            (owner_id,),
        )
        guest_ids = [row["id"] for row in cur.fetchall()]
        cur.execute(
            "DELETE FROM guest WHERE reservation_id IN "
            f"(SELECT id FROM reservation WHERE apartment_id IN {apartments})",
            (owner_id,),
        )
        cur.execute(
            "DELETE FROM guest_form_draft WHERE reservation_id IN "
            f"(SELECT id FROM reservation WHERE apartment_id IN {apartments})",
            (owner_id,),
        )
        cur.execute(f"DELETE FROM submission WHERE apartment_id IN {apartments}", (owner_id,))
        # Task 0008: door codes (also cascade; explicit for the same reason).
        cur.execute(f"DELETE FROM door_code WHERE apartment_id IN {apartments}", (owner_id,))
        cur.execute(f"DELETE FROM reservation WHERE apartment_id IN {apartments}", (owner_id,))
        cur.execute(
            f"DELETE FROM stay_fee_adjustment WHERE apartment_id IN {apartments}", (owner_id,)
        )
        cur.execute(f"DELETE FROM stay_fee_filing WHERE apartment_id IN {apartments}", (owner_id,))
        cur.execute(
            "INSERT INTO settings (key, value) VALUES ('invoice_purge_unlock', '1') "
            "ON CONFLICT(key) DO UPDATE SET value = '1'"
        )
        # Corrections first: they reference the invoice they correct.
        cur.execute(
            "DELETE FROM invoice_item WHERE invoice_id IN "
            "(SELECT id FROM invoice WHERE owner_user_id = ?)",
            (owner_id,),
        )
        cur.execute(
            "DELETE FROM invoice WHERE owner_user_id = ? AND corrects_invoice_id IS NOT NULL",
            (owner_id,),
        )
        cur.execute("DELETE FROM invoice WHERE owner_user_id = ?", (owner_id,))
        cur.execute(
            "UPDATE settings SET value = '' WHERE key = 'invoice_purge_unlock'"
        )
        # Queued mail carries guest addresses and must not outlive the workspace.
        cur.execute(
            f"DELETE FROM email_outbox WHERE owner_user_id = ? OR apartment_id IN {apartments}",
            (owner_id, owner_id),
        )
        # Also cascades from apartment; explicit so it never depends on the
        # foreign_keys pragma of whichever database runs this.
        cur.execute(f"DELETE FROM apartment_slug WHERE apartment_id IN {apartments}", (owner_id,))
        cur.execute("DELETE FROM apartment WHERE owner_user_id = ?", (owner_id,))
        cur.execute(f"DELETE FROM invoice_sequence WHERE legal_entity_id IN {entities}", (owner_id,))
        cur.execute("DELETE FROM legal_entity WHERE owner_user_id = ?", (owner_id,))
        cur.execute("DELETE FROM data_subject_request WHERE owner_user_id = ?", (owner_id,))
        cur.execute("DELETE FROM alert WHERE owner_user_id = ?", (owner_id,))
        # legal_acceptance has a NOT NULL account reference, so it cannot
        # outlive the account.
        cur.execute("DELETE FROM legal_acceptance WHERE user_account_id = ?", (owner_id,))
        cur.execute("DELETE FROM lifecycle_mail_sent WHERE user_account_id = ?", (owner_id,))
        # WP20: ad click and consent records belong to the account as well.
        cur.execute("DELETE FROM ad_click WHERE user_account_id = ?", (owner_id,))
        # Task 0003: login links (also cascade; explicit for the same reason).
        cur.execute("DELETE FROM login_token WHERE user_account_id = ?", (owner_id,))
        # Task 0004: passkeys and their ceremonies (also cascade).
        cur.execute("DELETE FROM passkey WHERE user_account_id = ?", (owner_id,))
        cur.execute("DELETE FROM webauthn_challenge WHERE user_account_id = ?", (owner_id,))
        # Brief 0225: urgent-alert devices and their queue (also cascade).
        cur.execute("DELETE FROM push_outbox WHERE user_account_id = ?", (owner_id,))
        cur.execute("DELETE FROM push_subscription WHERE user_account_id = ?", (owner_id,))
        cur.execute("DELETE FROM lock_account WHERE owner_user_id = ?", (owner_id,))
        # Brief 0411: the billing row goes with the account. UbyHost's own
        # invoices are accounting records kept 10 years: they only lose the
        # link (snapshot_json keeps the buyer as printed).
        cur.execute("DELETE FROM billing_account WHERE owner_user_id = ?", (owner_id,))
        # Brief 0443/0444: the operator's discount and the analytics snapshot go
        # with the billing row; the derived monthly snapshot is rebuilt from
        # invoices if ever needed.
        cur.execute("DELETE FROM billing_month_snapshot WHERE owner_user_id = ?", (owner_id,))
        # Brief 0425: payment requests carry a guest e-mail and note; they go
        # with the workspace. stripe_account mirrors status only (no secrets).
        cur.execute("DELETE FROM payment_request WHERE owner_user_id = ?", (owner_id,))
        cur.execute("DELETE FROM stripe_account WHERE owner_user_id = ?", (owner_id,))
        # Brief 0430-0434: the public page and its bookings go with the
        # property (CASCADE on apartment); holds expire on their own. The
        # page content is the host's own listing text (no guest data).
        for table in ("property_page", "property_slug", "property_slug_history", "booking_hold"):
            cur.execute(
                f"DELETE FROM {table} WHERE apartment_id IN"
                " (SELECT id FROM apartment WHERE owner_user_id = ?)",
                (owner_id,),
            )
        cur.execute(
            "UPDATE platform_invoice SET owner_user_id = NULL WHERE owner_user_id = ?", (owner_id,)
        )
        cur.execute("UPDATE founder_slot SET owner_user_id = NULL WHERE owner_user_id = ?", (owner_id,))
        cur.execute("DELETE FROM audit WHERE owner_user_id = ?", (owner_id,))
        # 0275: the welcome-back dates (last dashboard visit) go with the account.
        welcome_back.forget(cur, owner_id)
        cur.execute("DELETE FROM user_account WHERE id = ?", (owner_id,))
    # Files last: a rolled-back delete must not have lost the photos. One
    # failing file must not stop the rest; the orphan sweep retries it.
    for guest_id in guest_ids:
        try:
            passport_photos.delete_photo(guest_id)
        except OSError:
            log.exception("workspace deletion: photo for guest %s not removed", guest_id)


def _raise_due_notices(today: date) -> None:
    """Warn each owner whose records reach the end of their retention window.

    One card per owner per calendar month (the dedupe key carries the month).
    """
    days = config.RETENTION_NOTICE_DAYS
    month = today.strftime("%Y-%m")
    for owner_user_id, count in housebook.due_guest_counts(today, days).items():
        alerts.raise_alert(
            "warning",
            "retention_due",
            f"{count} guest record(s) reach the end of their retention period "
            f"within {days} days.",
            "Review the house book and export anything you still need: /housebook",
            dedupe_key=f"retention_due:{owner_user_id}:{month}",
            owner_user_id=owner_user_id,
            params={"count": count, "days": days},
        )


def _login_token_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Task 0003: delete login links a day after they expired.

    A link row holds the address it was sent to and a hash of its secret, and
    is useless once expired; the day of grace only keeps a just-expired link
    explainable ("this link no longer works") on the page it opens.
    """
    from . import login_link

    if owner_user_id is not None:
        # Scoped runs (one workspace) leave the shared login table alone.
        return 0
    return login_link.purge(dry_run=dry_run)


def _webauthn_challenge_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Task 0004: delete passkey ceremonies a day after they expired.

    A row is only the hash of a five-minute challenge; nothing in it is useful
    once it has expired. Passkeys themselves live as long as the account, or
    until the host removes them.
    """
    from . import passkeys

    if owner_user_id is not None:
        return 0
    return passkeys.purge(dry_run=dry_run)


def _door_code_pin_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Door codes: the PIN is only useful during the stay; wipe it a day after the code expires.

    The row stays for the stay's record.
    """
    if owner_user_id is not None:
        return 0
    cutoff = _days_ago_iso(1)
    where = "pin_enc IS NOT NULL AND valid_to IS NOT NULL AND valid_to < ?"
    params = (cutoff,)
    count = _scalar(f"SELECT COUNT(*) AS n FROM door_code WHERE {where}", params)
    if not dry_run and count:
        db.execute(
            "UPDATE door_code SET pin_enc = NULL, updated_at = ? WHERE "
            + where,
            (db.utcnow(), cutoff),
        )
    return count


def _entry_code_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Wipe apartment.entry_code_enc a day after entry_code_until or after archiving."""
    if owner_user_id is not None:
        return 0
    cutoff = _days_ago_iso(1)
    where = (
        "entry_code_enc IS NOT NULL AND ("
        "(COALESCE(entry_code_until, '') <> '' AND entry_code_until < ?) "
        "OR (COALESCE(archived_at, '') <> '' AND archived_at < ?))"
    )
    params = (cutoff, cutoff)
    count = _scalar(f"SELECT COUNT(*) AS n FROM apartment WHERE {where}", params)
    if not dry_run and count:
        db.execute(
            "UPDATE apartment SET entry_code_enc = NULL WHERE " + where,
            params,
        )
    
    new_where = (
        "apartment_id IN (SELECT a.id FROM apartment a WHERE COALESCE(a.archived_at, '') <> '' AND a.archived_at < ?) "
        "OR (COALESCE(valid_until, '') <> '' AND valid_until < ?)"
    )
    new_params = (cutoff, cutoff)
    try:
        new_count = _scalar(f"SELECT COUNT(*) AS n FROM apartment_entry_code WHERE {new_where}", new_params)
        if not dry_run and new_count:
            db.execute(
                "DELETE FROM apartment_entry_code WHERE " + new_where,
                new_params,
            )
        count += new_count
    except Exception as e:
        if "no such table" not in str(e):
            raise
    
    return count


def _cleaning_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Notes: event + 30 days. Shares: expiry + 30 days. Permanent PINs remain
    while configured; the cleaning-code worker wipes revoked PINs. Property
    instructions and source suppression records go with their parent records.
    """
    from . import cleaning
    return cleaning.purge(today, dry_run, owner_user_id)


def _push_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Brief 0225: alerts 30 days after they were queued; devices unseen 180 days."""
    from . import push
    return push.purge(dry_run=dry_run, owner_user_id=owner_user_id)


def _guide_import_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Brief 0347: imported listing text 7 days after the fetch; the request row after 60."""
    from . import guest_guide_import
    return guest_guide_import.purge(today, dry_run, owner_user_id)


def _guest_chat_step(today: date, dry_run: bool, owner_user_id: Optional[int]) -> int:
    """Brief 0350: Leon conversations 30 days after checkout (stay) or the last message (QR)."""
    from . import leon
    return leon.purge(today, dry_run, owner_user_id)


# Each step takes (today, dry_run, owner_user_id) and returns the affected count.
STEPS: List[tuple] = [
    ("guests", _run_guest_step),
    ("invoices", _run_invoice_step),
    ("platform_invoices", _platform_invoice_step),
    ("claim_emails", _claim_email_step),
    ("reservation_contacts", _reservation_contact_step),
    ("submitter_ips", _submitter_ip_step),
    ("empty_reservations", _empty_reservation_step),
    ("stay_fee_records", _stay_fee_records_step),
    ("audit_rows", _audit_retention_step),
    ("alerts", _alert_retention_step),
    ("rate_limit_events", _rate_limit_retention_step),
    ("havel_gap", _havel_gap_step),
    ("login_tokens", _login_token_step),
    ("webauthn_challenges", _webauthn_challenge_step),
    ("door_code_pins", _door_code_pin_step),
    ("entry_codes", _entry_code_step),
    ("cleaning", _cleaning_step),
    ("push", _push_step),
    ("guide_imports", _guide_import_step),
    ("guest_chats", _guest_chat_step),
    ("legal_acceptance", _acceptance_retention_step),
    ("workspaces", _workspace_deletion_step),
]


def _cutoffs(today: date) -> Dict[str, str]:
    """The cutoff each step applies, for its audit line (class, count, cutoff)."""
    guests = housebook.retention_cutoff(today).isoformat()
    contact = (today - timedelta(days=CLAIM_EMAIL_GRACE_DAYS)).isoformat()
    return {
        "guests": f"stay ended before {guests}",
        "invoices": f"issued before {invoices.retention_cutoff(today).isoformat()}",
        "platform_invoices": f"issued before {invoices.retention_cutoff(today).isoformat()}",
        "claim_emails": f"stay ended before {contact}",
        "reservation_contacts": f"stay ended before {contact}",
        "submitter_ips": (
            f"stay ended before {(today - timedelta(days=SUBMITTER_IP_GRACE_DAYS)).isoformat()}"
        ),
        "empty_reservations": f"stay ended before {guests}",
        "stay_fee_records": f"period before {guests}",
        "audit_rows": f"logged before {_days_ago_iso(config.AUDIT_RETENTION_DAYS)}",
        "alerts": f"resolved before {_days_ago_iso(config.ALERT_RETENTION_DAYS)}",
        "rate_limit_events": f"older than {config.RATE_LIMIT_RETENTION_HOURS} hours, Havel limits {HAVEL_LIMIT_DAYS} days",
        "havel_gap": f"created before {(today - timedelta(days=HAVEL_GAP_DAYS)).isoformat()}",
        "login_tokens": "expired more than 1 day ago",
        "webauthn_challenges": "expired more than 1 day ago",
        "door_code_pins": "valid_to more than 1 day ago",
        "entry_codes": "entry_code_until or archived more than 1 day ago",
        "cleaning": f"event or link expiry before {(today - timedelta(days=30)).isoformat()}",
        "push": "alert queued over 30 days ago, or device unseen for 180 days",
        "guide_imports": f"listing text fetched before {(today - timedelta(days=7)).isoformat()}, failed request rows before {(today - timedelta(days=60)).isoformat()}",
        "guest_chats": f"stay ended, or QR chat last used, before {(today - timedelta(days=30)).isoformat()}",
        "legal_acceptance": (
            f"inactive account, last login before {_days_ago_iso(config.AUDIT_RETENTION_DAYS)}"
        ),
        "workspaces": f"deletion due on or before {db.utcnow()}",
    }


def run(
    today: Optional[date] = None,
    *,
    dry_run: Optional[bool] = None,
    owner_user_id: Optional[int] = None,
) -> Dict[str, Any]:
    """Everything the retention schedule says may no longer be held.

    ``dry_run`` defaults to ``not config.RETENTION_AUTOPURGE``. Each step is
    wrapped so one failure does not stop the rest; the first failure is
    re-raised at the end so the scheduler marks the job failed. Every step
    that ran writes its own audit line (class, count, cutoff); the run as a
    whole is audited too and its summary stored for the Settings panel (FE-3).
    """
    today = today or date.today()
    if dry_run is None:
        dry_run = not config.RETENTION_AUTOPURGE

    counts: Dict[str, int] = {}
    failures: List[BaseException] = []

    cutoffs = _cutoffs(today)
    for name, step in STEPS:
        try:
            counts[name] = step(today, dry_run, owner_user_id)
        except Exception as exc:  # keep going; re-raised below
            failures.append(exc)
            continue
        db.audit_retention(
            name,
            counts[name],
            cutoffs.get(name, ""),
            owner_user_id=owner_user_id,
            dry_run=dry_run,
        )

    summary = {"dry_run": dry_run, "owner_user_id": owner_user_id, "counts": counts}
    db.audit("retention_run", json.dumps(summary), actor="system")
    db.set_setting(
        "retention_last_run", json.dumps({**summary, "at": db.utcnow()})
    )

    # The notice is a platform-wide view, so it is raised only on a global run,
    # not from the owner-scoped Settings button.
    if owner_user_id is None:
        try:
            _raise_due_notices(today)
        except Exception as exc:
            failures.append(exc)

    if failures:
        raise failures[0]
    return summary
