"""Fetching and interpreting OTA iCal feeds (Airbnb, Booking.com, Agoda, …).

What these feeds actually carry is very little, and the design has to accept
that rather than pretend otherwise:

* **Airbnb** (help.airbnb.com/article/99): DTSTART, DTEND, UID, SUMMARY
  ("Reserved", or "Airbnb (Not available)" for host blocks) and a DESCRIPTION
  with the reservation URL and the last four digits of the guest phone. No name,
  no e-mail, no headcount — guest details were removed in December 2019.
  **Cancellations** are not flagged; the VEVENT simply disappears on the next
  poll (same as most OTAs).

* **Booking.com** (partner.booking.com calendar sync): dates and a UID, with a
  generic "CLOSED - Not available" summary for both real bookings and manual
  closures — indistinguishable in the feed. Hosts can mark a false positive as
  "ignored". Poll interval is up to ~2 hours. Cancellations = event removed.

* **Agoda** (partnerhub.agoda.com calendar connections): standard iCal export
  for single-room NHA listings; refreshes several times per day. Same
  block-or-booking model as other OTAs — dates + UID, little guest metadata.

* **Vrbo / Expedia / TripAdvisor / Trip.com**: same iCal pattern — blocked
  dates and reservations as VEVENT rows; cancellations by removal. Some exports
  include guest first name in SUMMARY (legacy); treat as a hint only.

* **STATUS:CANCELLED** (RFC 5545): rarely used by OTAs but honoured when
  present instead of waiting for the event to vanish.

Because feeds only say *someone is arriving on these dates*, that is enough to
open a stay record and start chasing guest data. A stay the host recognises as
not a guest stay can be marked "ignored" and will stay that way across syncs.

Two things these feeds can express that this model cannot are reported to the
host instead of being guessed at: a repeating event (``RRULE``/``RDATE``) is
imported as its first occurrence only, and a UID that appears more than once in
one document is imported once.
"""
from __future__ import annotations

import contextvars
import hashlib
import json
import logging
import re
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import date, datetime, timedelta, timezone
from typing import Any, Dict, List, Optional
from zoneinfo import ZoneInfo

from icalendar import Calendar

from . import alerts, config, db, deadlines, host_i18n, mail_notify, push, reporting
from .feed_fetch import CalendarFetchError, fetch_calendar
from .feed_url import FeedUrlError

log = logging.getLogger("ubyhost.icalsync")

# Summaries that mean "not a guest stay". Airbnb and Vrbo are explicit about
# blocks; Booking.com is not, which is why its feeds are treated as bookings.
BLOCK_PATTERNS = (
    r"not available",
    r"unavailable",
    r"blocked",
    r"nedostupn",
    r"blokov",
    r"^busy$",
    r"preparation",
    r"airbnb \(not available\)",
    r"owner block",
    r"host block",
    r"maintenance",
    r"^closed$",
)
_BLOCK_RE = re.compile("|".join(BLOCK_PATTERNS), re.IGNORECASE)

_URL_RE = re.compile(r"(https?://\S+)")
# Airbnb writes "Phone Number (Last 4 Digits): 0431" - the label itself contains
# a digit, so match the trailing group on the line rather than skipping non-digits.
_PHONE_RE = re.compile(r"phone[^\n]*?(\d{4})\s*$", re.IGNORECASE | re.MULTILINE)
_EMAIL_RE = re.compile(r"[\w.+-]+@[\w-]+\.[\w.]+")
_GENERIC_SUMMARY_RE = re.compile(
    r"^(reserved|closed|closed\s*-\s*not available|booking|busy|reservation|booked)$",
    re.IGNORECASE,
)

# Host-facing labels for known calendar sources (stored in reservation.source).
PLATFORM_HINTS = (
    ("airbnb", ("airbnb",)),
    ("booking", ("booking.com", "booking")),
    ("agoda", ("agoda",)),
    ("vrbo", ("vrbo", "homeaway")),
    ("expedia", ("expedia",)),
    ("tripadvisor", ("tripadvisor", "flipkey")),
    ("trip", ("trip.com", "ctrip")),
    ("google", ("google.com/calendar", "calendar.google")),
    ("apple", ("icloud.com",)),
    ("echalupy", ("e-chalupy", "echalupy")),
)


class FeedError(Exception):
    pass


# Properties that make an event repeat. We import the first occurrence only -
# expanding a recurrence would invent stays (and reporting deadlines) the feed
# never confirmed - so a host has to be told the rest are missing.
RECURRENCE_PROPERTIES = ("RRULE", "RDATE", "EXDATE")

# A feed must still return at least this fraction of the future stays already
# stored for it before any of them is treated as cancelled upstream. Below it,
# the sync is assumed to be broken rather than the calendar empty. The fraction
# is counted over the stays we hold that the feed actually returned, never over
# the raw event count: a feed that answers with ten unrelated UIDs is a
# different calendar, not evidence that ten bookings were cancelled.
FEED_COMPLETENESS_THRESHOLD = 0.5


class FeedText(str):
    """Calendar text that also carries what the server said about it.

    A plain ``str`` everywhere it is used as one. ``not_modified`` is True when
    the server answered 304 to a conditional request; the text is empty then.
    """

    etag: Optional[str] = None
    last_modified: Optional[str] = None
    not_modified: bool = False


def fetch_feed(
    url: str, etag: Optional[str] = None, last_modified: Optional[str] = None
) -> str:
    """Download a feed, conditionally when the previous answer's validators are given."""
    try:
        fetched = fetch_calendar(url, etag=etag, last_modified=last_modified)
    except CalendarFetchError as exc:
        raise FeedError(str(exc)) from exc
    except FeedUrlError as exc:
        raise FeedError(str(exc)) from exc
    text = FeedText(fetched.text)
    text.etag = fetched.etag
    text.last_modified = fetched.last_modified
    text.not_modified = fetched.not_modified
    return text


def _feed_value(feed, key: str) -> Any:
    """A column of a feed row that an older caller's row may not carry."""
    try:
        return feed[key]
    except (KeyError, IndexError):
        return None


_DTSTAMP_LINE = re.compile(r"^DTSTAMP[;:].*\n?", re.IGNORECASE | re.MULTILINE)


def body_digest(ics_text: str) -> str:
    """Hash the feed without line-ending or DTSTAMP noise: Booking.com and Airbnb stamp DTSTAMP at request time."""
    normalised = _DTSTAMP_LINE.sub("", ics_text.replace("\r\n", "\n"))
    return hashlib.sha256(normalised.encode("utf-8", errors="replace")).hexdigest()


def _trusted_for_skip(feed) -> bool:
    """Only a feed whose last read fully succeeded may skip the next one.

    After an error or an incomplete ("suspect") answer the calendar is read and
    reconciled again even if it has not changed, so the failure is re-checked
    rather than frozen in place by a 304.
    """
    return _feed_value(feed, "last_status") == "ok" and bool(_feed_value(feed, "body_sha256"))


def _download(feed) -> str:
    """The feed's calendar text, sent with its stored validators when it may skip."""
    if _trusted_for_skip(feed):
        etag = _feed_value(feed, "etag")
        last_modified = _feed_value(feed, "last_modified")
        if etag or last_modified:
            return fetch_feed(feed["url"], etag=etag, last_modified=last_modified)
    return fetch_feed(feed["url"])


def _validator_values(text: str) -> Dict[str, Any]:
    values: Dict[str, Any] = {}
    etag = getattr(text, "etag", None)
    last_modified = getattr(text, "last_modified", None)
    if etag:
        values["etag"] = etag
    if last_modified:
        values["last_modified"] = last_modified
    return values


def _as_date(value: Any) -> Optional[date]:
    """The local calendar date an iCal value means.

    ``DTSTART:20260910T230000Z`` is 10 September 23:00 UTC, which in Prague is
    01:00 on the 11th: taking ``.date()`` off the aware datetime stores a stay
    that starts a day early. So an aware value is converted to
    ``config.TIMEZONE`` first. A floating value (no tzinfo) already means local
    wall-clock time to the feed's author, and a ``VALUE=DATE`` value is a bare
    date, so both are taken as they are.
    """
    if isinstance(value, datetime):
        if value.tzinfo is not None:
            value = value.astimezone(ZoneInfo(config.TIMEZONE))
        return value.date()
    if isinstance(value, date):
        return value
    return None


def _event_status(component) -> str:
    raw = component.get("STATUS")
    return str(raw).strip().upper() if raw else ""


def is_block(summary: str) -> bool:
    text = (summary or "").strip()
    # Booking.com's export uses this exact wording for real reservations as well as
    # manual closures. We import them all as stays; the host can mark a false
    # positive as "ignored" on the stay page.
    if re.match(r"^CLOSED\s*-\s*Not available$", text, re.IGNORECASE):
        return False
    return bool(_BLOCK_RE.search(text))


def _guest_name_hint(summary: str) -> str:
    """Some feeds still put a first name in SUMMARY; use it only as a hint."""
    text = (summary or "").strip()
    if not text or _GENERIC_SUMMARY_RE.match(text) or is_block(text):
        return ""
    return text[:80]


def _synthetic_uid(summary: str, description: str, sequence: str) -> str:
    """A key for a feed that sends no UID at all.

    Deliberately not built from the dates: a UID-less booking that moves would
    otherwise look like a new booking and the old one would be cancelled, losing
    the guest details collected against it.
    """
    digest = hashlib.sha1(
        "\x1f".join([summary or "", description or "", sequence or ""]).encode("utf-8")
    ).hexdigest()
    return f"synthetic-{digest[:16]}"


def _synthetic_digest(uid: str) -> str:
    """The wording digest inside a W4.6 synthetic key, or "" for any other key."""
    rest = uid[len("synthetic-"):]
    digest = rest.split("-")[0]
    return digest if re.fullmatch(r"[0-9a-f]{16}", digest) else ""


def _ambiguous_synthetic_keys(components: List[Any]) -> set:
    """Wording digests this feed uses for more than one unlabelled booking.

    Keying every UID-less event by its dates would make a moved booking look new
    again, so the dates only join the key for the bookings whose wording really
    does collide. Which of them collide is a property of the whole feed, not of
    one event, so it is decided before the events are read - a twin leaving the
    feed must not change the surviving booking's key.
    """
    counts: Dict[str, int] = {}
    for component in components:
        if str(component.get("UID") or "").strip():
            continue
        if not component.get("DTSTART"):
            continue
        key = _synthetic_uid(
            str(component.get("SUMMARY") or "").strip(),
            str(component.get("DESCRIPTION") or "").replace("\\n", "\n").strip(),
            str(component.get("SEQUENCE") or "").strip(),
        )
        counts[key] = counts.get(key, 0) + 1
    return {key for key, count in counts.items() if count > 1}


def _synthetic_aliases(uid: str, legacy: str, event: Dict[str, Any]) -> List[str]:
    """Earlier keys this UID-less event may already be stored under.

    Two schemes came before: the dates embedded in the key (pre-W4.6), and the
    wording digest on its own. The digest alone is still the key whenever a
    booking's wording is unique in its feed, so a booking moves between the bare
    digest and the dated one as twins come and go; both directions have to be
    recognised, or the stay is cancelled and the guests on it are stranded.
    """
    aliases = [legacy]
    digest = _synthetic_digest(uid)
    if digest:
        bare = f"synthetic-{digest}"
        aliases += [bare, f"{bare}-{event['date_from']}"]
    return [alias for alias in aliases if alias and alias != uid]


def _legacy_synthetic_uid(date_from: str, date_to: str, summary: str) -> str:
    """The key used before W4.6, which embedded the dates. Read-only."""
    return f"synthetic-{date_from}-{date_to}-{summary[:20]}"


def parse_events(ics_text: str) -> List[Dict[str, Any]]:
    """Extract the stays from an iCal document."""
    calendar = Calendar.from_ical(ics_text)
    calendar_cancelled = str(calendar.get("METHOD") or "").strip().upper() == "CANCEL"
    events: List[Dict[str, Any]] = []
    components = list(calendar.walk("VEVENT"))
    ambiguous = _ambiguous_synthetic_keys(components)
    for component in components:
        start = _as_date(component.get("DTSTART").dt) if component.get("DTSTART") else None
        end_prop = component.get("DTEND")
        end = _as_date(end_prop.dt) if end_prop else None
        if not start:
            continue
        if not end:
            duration_prop = component.get("DURATION")
            duration = duration_prop.dt if duration_prop else None
            if isinstance(duration, timedelta) and duration > timedelta(0):
                end = start + duration
            else:
                # A stay with no end or duration is treated as a single night.
                end = start + timedelta(days=1)

        summary = str(component.get("SUMMARY") or "").strip()
        description = str(component.get("DESCRIPTION") or "").replace("\\n", "\n").strip()
        sequence = str(component.get("SEQUENCE") or "").strip()
        uid = str(component.get("UID") or "").strip()
        if not uid:
            # Fall back to a stable synthetic key so re-syncs do not duplicate.
            uid = _synthetic_uid(summary, description, sequence)
            if uid in ambiguous:
                # Two bookings this feed left unlabelled and identically worded
                # are still two bookings. The collision is ours, not the feed's,
                # so the dates keep them apart and neither is dropped as a
                # duplicate - and every member of the colliding group carries
                # its date, so removing one twin leaves the others' keys alone.
                uid = f"{uid}-{start.isoformat()}"

        status = _event_status(component)
        url_match = _URL_RE.search(description) or _URL_RE.search(str(component.get("URL") or ""))
        phone_match = _PHONE_RE.search(description)
        email_match = _EMAIL_RE.search(description)

        events.append(
            {
                "uid": uid,
                "date_from": start.isoformat(),
                "date_to": end.isoformat(),
                "summary": summary,
                "description": description,
                "is_block": is_block(summary),
                "is_cancelled": calendar_cancelled or status in ("CANCELLED", "CANCELED"),
                "recurring": any(component.get(name) for name in RECURRENCE_PROPERTIES),
                "reservation_url": url_match.group(1).rstrip(".,);") if url_match else None,
                "phone_last4": phone_match.group(1) if phone_match else None,
                "guest_email": email_match.group(0) if email_match else None,
                "name_hint": _guest_name_hint(summary),
            }
        )
    return events


def platform_of(url: str, ics_text: str = "") -> str:
    """Which portal a calendar came from, for labelling stays on the dashboard."""
    text = f"{url or ''} {ics_text[:800]}".lower()
    for name, hints in PLATFORM_HINTS:
        if any(hint in text for hint in hints):
            return name
    return "ical"


def _send_in_flight(reservation_id: int) -> bool:
    """True while this stay's dates must not follow the calendar yet.

    The SOAP payload is built from the stay window at send time. Rewriting
    ``stay_from`` / ``stay_to`` (or the reservation dates that back them) while
    a send may still be landing leaves the house book on the new window after
    the guest is marked sent with the old one. That is true for a live
    ``submission_claim``, and also after the claim is released: a timeout or
    5xx becomes ``outcome_unknown`` and the sweep will not retry (OD-1), but
    the register may already hold the old window. A crash-stuck ``running``
    batch is the same fact until ``recover_stale_submissions`` rewrites it
    (that pass has no age test, only a stale claim). No guest points at a
    ``running`` batch, only at ``outcome_unknown``, so ``submission.guest_ids``
    is the only link to it and is read here, with no age limit: a move is
    deferred until the batch is resolved, never applied over it.
    Guests already ``sent`` (including filed by hand) do not freeze the
    booking: their own windows stay put, and the reservation can follow the
    calendar so the host sees the move.
    """
    live_after = time.time() - reporting.SUBMISSION_CLAIM_TTL_SECONDS
    if db.query_one(
        "SELECT 1 AS n FROM submission_claim c "
        "JOIN guest g ON g.id = c.guest_id "
        "WHERE g.reservation_id = ? AND g.archived_at IS NULL AND c.claimed_at >= ? "
        "LIMIT 1",
        (reservation_id, live_after),
    ):
        return True
    return _pointed_at_open_submission(reservation_id) or _running_submission_covers_stay(
        reservation_id
    )


# A cancel waits for a send whose claim is gone only this long: the sweep
# (every SUBMIT_SWEEP_MINUTES) recovers and resends it well inside the window,
# and a row older than this is reported to the host instead of held for ever.
RUNNING_CANCEL_DEFER_SECONDS = 30 * 60


def _pointed_at_open_submission(reservation_id: int) -> bool:
    """An unsent guest of the stay points at a running or outcome_unknown batch."""
    return bool(
        db.query_one(
            "SELECT 1 AS n FROM guest g "
            "JOIN submission s ON s.id = g.submission_id "
            "WHERE g.reservation_id = ? AND g.archived_at IS NULL "
            "AND g.submit_state != ? AND s.state IN ('running', 'outcome_unknown') "
            "LIMIT 1",
            (reservation_id, reporting.SENT),
        )
    )


def _running_submission_covers_stay(reservation_id: int, newer_than: Optional[str] = None) -> bool:
    """A `running` batch of this apartment lists an unsent guest of the stay.

    A guest is not pointed at a running batch, only ``submission.guest_ids``
    names it. ``newer_than`` (an ISO UTC stamp) limits the rows by ``created_at``.
    """
    guests = {
        row["id"]
        for row in db.query(
            "SELECT id FROM guest WHERE reservation_id = ? AND archived_at IS NULL "
            "AND submit_state != ?",
            (reservation_id, reporting.SENT),
        )
    }
    if not guests:
        return False
    sql = (
        "SELECT s.guest_ids FROM submission s JOIN reservation r "
        "ON r.apartment_id = s.apartment_id WHERE r.id = ? AND s.state = 'running'"
    )
    params: List[Any] = [reservation_id]
    if newer_than:
        sql += " AND s.created_at >= ?"
        params.append(newer_than)
    for row in db.query(sql, params):
        try:
            listed = json.loads(row["guest_ids"] or "[]")
        except ValueError:
            continue
        if guests & set(listed):
            return True
    return False


def _running_defers_cancel(reservation_id: int) -> bool:
    cutoff = (
        datetime.now(timezone.utc) - timedelta(seconds=RUNNING_CANCEL_DEFER_SECONDS)
    ).replace(microsecond=0).isoformat()
    return _running_submission_covers_stay(reservation_id, cutoff)


def _alert_if_filing_in_doubt(reservation: Any, apartment_id: int) -> None:
    """After a cancel: tell the host the register may hold this stay's guests."""
    if not (
        _pointed_at_open_submission(reservation["id"])
        or _running_submission_covers_stay(reservation["id"])
    ):
        return
    alerts.raise_alert(
        "warning",
        "cancelled_filing_unconfirmed",
        f"A stay from {reservation['date_from']} was cancelled in the calendar while the "
        "report of its guests to the police was unconfirmed.",
        "Check in UbyPort whether the guests are listed.",
        dedupe_key=f"cancelled_filing_unconfirmed:{reservation['id']}",
        apartment_id=apartment_id,
        reservation_id=reservation["id"],
        params={"date": reservation["date_from"]},
    )


def _update_reservation_unless_claimed(
    existing, values: dict, move: Optional[dict] = None
) -> bool:
    """Write a date move only if no live submission_claim covers the stay.

    In one transaction: take the claim path's per-guest advisory locks (all
    the stay's guests, ascending id, ``db.lock_key(cur, "guest", id)``), then
    run one conditional UPDATE. A claim that committed first is then visible to
    the NOT EXISTS; a claim that comes later waits for this commit. The stored
    dates must be unchanged too, so a host edit in between is deferred, not
    overwritten. False means skipped: the caller keeps the stored dates and the
    next sync retries.

    ``move`` (``apartment_id``, ``new_from``, ``new_to``) also fits the unsent
    guest windows in this same transaction, under the same locks, and only
    when the UPDATE applied; a skipped move changes nothing. The helper writes
    ``move["moved"]`` (windows fitted) and ``move["reason"]`` (``"claimed"``
    when a live claim exists, ``"changed"`` when the stored dates moved).
    ``values`` must then hold ``updated_at``.
    """
    live_after = time.time() - reporting.SUBMISSION_CLAIM_TTL_SECONDS
    sets = ", ".join(f"{k} = ?" for k in values)
    fitted: List[str] = []
    owner_user_id = None
    reason = ""
    with db.immediate() as cur:
        cur.execute(
            "SELECT id FROM guest WHERE reservation_id = ? ORDER BY id", (existing["id"],)
        )
        for locked in cur.fetchall():
            db.lock_key(cur, "guest", locked["id"])
        cur.execute(
            f"UPDATE reservation SET {sets} WHERE id = ? "
            f"AND {db.null_safe_eq('date_from')} AND {db.null_safe_eq('date_to')} "
            "AND NOT EXISTS (SELECT 1 FROM submission_claim c "
            "JOIN guest g ON g.id = c.guest_id "
            "WHERE g.reservation_id = reservation.id "
            "AND g.archived_at IS NULL AND c.claimed_at >= ?)",
            list(values.values())
            + [existing["id"], existing["date_from"], existing["date_to"], live_after],
        )
        applied = cur.rowcount == 1
        if move is not None and applied:
            cur.execute(
                "SELECT owner_user_id FROM apartment WHERE id = ?", (move["apartment_id"],)
            )
            row = cur.fetchone()
            owner_user_id = row["owner_user_id"] if row else None
            fitted = _fit_windows_in_tx(
                cur,
                existing["id"],
                move["new_from"],
                move["new_to"],
                values["updated_at"],
                live_after,
            )
        elif move is not None:
            cur.execute(
                "SELECT 1 AS n FROM submission_claim c JOIN guest g ON g.id = c.guest_id "
                "WHERE g.reservation_id = ? AND g.archived_at IS NULL "
                "AND c.claimed_at >= ? LIMIT 1",
                (existing["id"], live_after),
            )
            reason = "claimed" if cur.fetchone() else "changed"
    if move is not None:
        move["reason"] = reason
        move["moved"] = len(fitted)
        # After the commit: a crash can lose an audit line, never split the move.
        for detail in fitted:
            db.audit("guest_stay_window_fitted", detail, owner_user_id=owner_user_id)
    return applied


def _fit_windows_in_tx(
    cur, reservation_id: int, new_from: str, new_to: str, now: str, live_after: float
) -> List[str]:
    """Trim unsent guest stay windows to a booking that moved, on ``cur``.

    Runs inside ``_update_reservation_unless_claimed``'s transaction, with the
    stay's guest locks held. Returns one audit detail per guest changed.
    """
    from . import validation

    new_start = validation.parse_iso_date(new_from)
    new_end = validation.parse_iso_date(new_to)
    if not new_start or not new_end:
        return []
    cur.execute(
        "SELECT id, stay_from, stay_to, submit_state FROM guest "
        "WHERE reservation_id = ? AND archived_at IS NULL AND submit_state != ?",
        (reservation_id, reporting.SENT),
    )
    details: List[str] = []
    for guest in cur.fetchall():
        sf = validation.parse_iso_date(guest["stay_from"]) or new_start
        st = validation.parse_iso_date(guest["stay_to"]) or new_end
        fitted_from = max(sf, new_start)
        fitted_to = min(st, new_end)
        if fitted_from >= fitted_to:
            fitted_from, fitted_to = new_start, new_end
        new_sf, new_st = fitted_from.isoformat(), fitted_to.isoformat()
        if guest["stay_from"] == new_sf and guest["stay_to"] == new_st:
            continue
        # Compare-and-set: a guest the register already accepted, or whose last
        # send has no clear answer, must keep the window that went on the wire.
        cur.execute(
            "UPDATE guest SET stay_from = ?, stay_to = ?, updated_at = ? "
            f"WHERE id = ? AND {db.null_safe_eq('submit_state')} "
            "AND NOT EXISTS (SELECT 1 FROM submission_claim "
            "WHERE guest_id = ? AND claimed_at >= ?) "
            "AND (submission_id IS NULL OR NOT EXISTS ("
            "SELECT 1 FROM submission WHERE id = guest.submission_id "
            "AND state IN ('running', 'outcome_unknown')))",
            (
                new_sf,
                new_st,
                now,
                guest["id"],
                guest["submit_state"],
                guest["id"],
                live_after,
            ),
        )
        if cur.rowcount != 1:
            continue
        details.append(
            f"guest={guest['id']} reservation={reservation_id} "
            f"was={guest['stay_from']}..{guest['stay_to']} now={new_sf}..{new_st}"
        )
    return details


def _warn_if_guests_registered(reservation, apartment_id: int, variant: str) -> None:
    """A cancelled stay that already has guest forms is never filed: say so.

    Some portals re-issue a booking under a new UID when it is modified, so a
    stay with completed forms may simply have moved. The host decides.
    """
    # Only guests the police still expect: Czech nationals are never filed.
    registered = db.query_one(
        "SELECT COUNT(*) AS n FROM guest WHERE reservation_id = ? AND archived_at IS NULL "
        "AND submit_state NOT IN ('sent', 'not_required')",
        (reservation["id"],),
    )
    if not registered or not registered["n"]:
        return
    alerts.raise_alert(
        "warning",
        "cancelled_with_guests",
        f"A stay from {reservation['date_from']} with guest forms was cancelled in the calendar.",
        "Nothing will be reported for it. If the booking only moved, set the stay back to Active.",
        dedupe_key=f"cancelled_with_guests:{reservation['id']}",
        apartment_id=apartment_id,
        reservation_id=reservation["id"],
        params={"date": reservation["date_from"], "variant": variant},
    )
    mail_notify.cancelled_with_guests(apartment_id, reservation["id"], variant)
    push.cancelled_with_guests(apartment_id, reservation["id"])


def _cancel_reservation_unless_claimed(reservation_id: int, now: str) -> bool:
    """Cancel a stay only if no live submission_claim covers it.

    One transaction, as for a date move: the claim path's per-guest advisory
    locks (all the stay's guests, ascending id), then one conditional UPDATE,
    so a claim that committed first is seen and a claim that comes later waits.
    False means skipped: the stay stays active and the next sync retries.
    """
    live_after = time.time() - reporting.SUBMISSION_CLAIM_TTL_SECONDS
    with db.immediate() as cur:
        cur.execute(
            "SELECT id FROM guest WHERE reservation_id = ? ORDER BY id", (reservation_id,)
        )
        for locked in cur.fetchall():
            db.lock_key(cur, "guest", locked["id"])
        cur.execute(
            "UPDATE reservation SET status = 'cancelled', updated_at = ? "
            "WHERE id = ? AND status = 'active' "
            "AND NOT EXISTS (SELECT 1 FROM submission_claim c "
            "JOIN guest g ON g.id = c.guest_id "
            "WHERE g.reservation_id = reservation.id "
            "AND g.archived_at IS NULL AND c.claimed_at >= ?)",
            (now, reservation_id, live_after),
        )
        return cur.rowcount == 1


def _cancel_existing_stay(apartment_id: int, uid: str, date_from: str, now: str, stats: Dict[str, Any]) -> bool:
    """Mark an active future stay as cancelled when the feed signals cancellation.

    Returns True when the cancel was deferred because a send is in flight.
    """
    existing = db.query_one(
        "SELECT * FROM reservation WHERE apartment_id = ? AND uid = ?",
        (apartment_id, uid),
    )
    if not existing or existing["status"] != "active":
        return False
    if existing["date_from"] < deadlines.local_now().date().isoformat():
        return False
    reported = db.query_one(
        "SELECT COUNT(*) AS n FROM guest WHERE reservation_id = ? AND submit_state = ?",
        (existing["id"], reporting.SENT),
    )
    if reported and reported["n"]:
        alerts.raise_alert(
            "warning",
            "cancelled_after_report",
            f"A stay from {existing['date_from']} was cancelled in the calendar after it had "
            "already been reported to the police.",
            "Check whether the booking was cancelled or merely moved.",
            dedupe_key=f"cancelled_after_report:{existing['id']}",
            apartment_id=apartment_id,
            reservation_id=existing["id"],
            params={"date": existing["date_from"], "variant": "cancelled"},
        )
        return False
    if _running_defers_cancel(existing["id"]) or not _cancel_reservation_unless_claimed(
        existing["id"], now
    ):
        log.warning(
            "ical_cancel_deferred_in_flight apartment_id=%s reservation_id=%s",
            apartment_id,
            existing["id"],
        )
        return True
    from . import claim as stay_claim

    stay_claim.expire_on_cancel(existing)
    _alert_if_filing_in_doubt(existing, apartment_id)
    _warn_if_guests_registered(existing, apartment_id, "cancelled")
    stats["cancelled"] += 1
    return False


def _existing_reservation(apartment_id: int, event: Dict[str, Any], now: str):
    """The stored stay this event refers to, or None.

    Before W4.6 a UID-less event was keyed by its dates, so a moved one looked
    brand new. Rows still carrying that old key are re-keyed on first sight -
    without this, the very first sync after the change would cancel every
    UID-less stay and create a second copy of it, stranding the guest details
    already collected against the original.
    """
    uid = event["uid"]
    row = db.query_one(
        "SELECT * FROM reservation WHERE apartment_id = ? AND uid = ?",
        (apartment_id, uid),
    )
    if row or not uid.startswith("synthetic-"):
        return row
    legacy = _legacy_synthetic_uid(event["date_from"], event["date_to"], event["summary"])
    for candidate in _synthetic_aliases(uid, legacy, event):
        row = db.query_one(
            "SELECT * FROM reservation WHERE apartment_id = ? AND uid = ?",
            (apartment_id, candidate),
        )
        if not row:
            continue
        # The wording alone does not identify a stay: two identically worded
        # bookings differ only by their dates. An alias that is not the dated
        # legacy key therefore has to match the dates exactly, or a booking that
        # merely shares its wording would be re-keyed onto the wrong stay.
        if candidate != legacy and (
            row["date_from"] != event["date_from"] or row["date_to"] != event["date_to"]
        ):
            continue
        db.update("reservation", row["id"], {"uid": uid, "updated_at": now})
        adopted = dict(row)
        adopted["uid"] = uid
        log.info("ical_synthetic_uid_rekeyed apartment_id=%s reservation_id=%s", apartment_id, row["id"])
        return adopted
    return None


def _reopen_guest_access(reservation_id: int) -> bool:
    """Undo a cancellation's guest-access lock, if it is actually set.

    ``claim.reopen_guest_access`` stamps ``guest_access_reopened_at`` whatever
    it finds, so calling it on a stay that was never locked would record a
    reopening that never happened.
    """
    row = db.query_one(
        "SELECT guest_access_locked_at FROM reservation_claim WHERE reservation_id = ?",
        (reservation_id,),
    )
    if not row or not row["guest_access_locked_at"]:
        return False
    from . import claim as stay_claim

    stay_claim.reopen_guest_access(reservation_id)
    return True


def _report_import_limits(
    feed, duplicate_uids: List[str], recurring_uids: List[str], events: List[Dict[str, Any]]
) -> None:
    """Warn about events this importer knowingly does not represent in full.

    Neither is guessed at: a duplicate UID would reconcile two stays onto one
    row, and expanding a recurrence would invent stays and reporting deadlines
    the feed never confirmed. Both leave the host something to do by hand, so
    silence is not an option.
    """
    summaries = {event["uid"]: event["summary"] for event in events}
    property_name = feed["own_name"] or feed["label"] or feed["id"]
    for kind, uids in (
        ("feed_duplicate_uid", duplicate_uids),
        ("feed_recurring_event", recurring_uids),
    ):
        key = f"{kind}:{feed['id']}"
        if not uids:
            alerts.resolve(key)
            continue
        alerts.raise_alert(
            "warning",
            kind,
            host_i18n.translate(
                host_i18n.DEFAULT_LANGUAGE, f"notification.{kind}.title", property=property_name
            ),
            host_i18n.translate(host_i18n.DEFAULT_LANGUAGE, f"notification.reason.{kind}"),
            dedupe_key=key,
            apartment_id=feed["apartment_id"],
        )
        log.warning(
            "ical_%s apartment_id=%s feed_id=%s count=%s summaries=%s",
            kind,
            feed["apartment_id"],
            feed["id"],
            len(uids),
            "; ".join((summaries.get(uid) or uid) for uid in uids[:5]),
        )


def _record_feed_failure(feed, exc: BaseException, now: str) -> None:
    """A feed that threw anywhere must not keep a healthy-looking status.

    Called from both places a sync can die: the fetch/parse step, and the
    reconciliation itself, which ``sync_all`` catches per feed. Recording it
    only in the first left a feed whose reconcile crashed reading ``ok`` from
    the previous run, so the dashboard showed a healthy calendar and the host
    was never told that nothing had been imported.
    """
    db.update(
        "ical_feed",
        feed["id"],
        {
            "last_sync_at": now,
            "last_checked_at": now,
            "last_status": "error",
            "last_error": str(exc),
        },
    )
    alerts.raise_alert(
        "warning",
        "feed_error",
        f"Calendar '{feed['own_name'] or feed['label'] or feed['id']}' could not be synchronised.",
        str(exc),
        dedupe_key=f"feed_error:{feed['id']}",
        apartment_id=feed["apartment_id"],
        params={
            "feed": feed["own_name"] or feed["label"] or feed["id"],
            "error": str(exc),
        },
    )


def sync_feed(
    feed, keep_past_days: int = 400, ics_text: Optional[str] = None
) -> Dict[str, Any]:
    """Reconcile one feed into the reservation table.

    ``ics_text`` lets a caller supply calendar text the server already holds,
    so demo seeding never depends on the network or on fetching from itself.
    """
    now = db.utcnow()
    stats = {
        "created": 0, "updated": 0, "cancelled": 0, "blocks_skipped": 0, "outcome": "changed",
    }
    try:
        if ics_text is None:
            ics_text = _download(feed)
        if getattr(ics_text, "not_modified", False):
            # 304: the calendar is what was read last time. Only the check is
            # recorded; last_sync_at still names the last read of the calendar.
            db.update(
                "ical_feed", feed["id"], {"last_checked_at": now, **_validator_values(ics_text)}
            )
            return {**stats, "outcome": "not_modified"}
        digest = body_digest(ics_text)
        if _trusted_for_skip(feed) and digest == _feed_value(feed, "body_sha256"):
            # Same bytes as the last good read: parsing and reconciling them
            # again would change nothing.
            db.update(
                "ical_feed", feed["id"], {"last_checked_at": now, **_validator_values(ics_text)}
            )
            return {**stats, "outcome": "unchanged"}
        events = parse_events(ics_text)
    except Exception as exc:
        # Deliberately broad: an unexpected exception from one malformed feed
        # must not abort the sync of every other apartment.
        _record_feed_failure(feed, exc, now)
        return {"error": str(exc), **stats}
    # Written with the status at the end, so a read whose reconciliation
    # fails part-way is never mistaken for a good one to skip next time.
    read = {"last_checked_at": now, "body_sha256": digest, **_validator_values(ics_text)}

    alerts.resolve(f"feed_error:{feed['id']}")
    platform = platform_of(feed["url"], ics_text)
    seen_uids: List[str] = []
    handled_uids: set = set()
    duplicate_uids: List[str] = []
    recurring_uids: List[str] = []
    deferred_in_flight = False

    for event in events:
        if event["uid"] in handled_uids:
            # [F6] Two events under one UID reconcile against the same row, so
            # the second would silently overwrite the first. The first wins and
            # the host is told, because one of the two stays is missing.
            duplicate_uids.append(event["uid"])
            continue
        handled_uids.add(event["uid"])
        if event["is_block"]:
            stats["blocks_skipped"] += 1
            blocked = db.query_one(
                "SELECT id, status FROM reservation WHERE apartment_id = ? AND uid = ?",
                (feed["apartment_id"], event["uid"]),
            )
            if blocked and blocked["status"] == "active":
                # [F13] The block wording lives in free-text SUMMARY, so a host
                # who renames a booking must not lose the stay. A block counts
                # only at first sight: the row exists, so the event keeps it
                # alive and the sweep below cannot cancel it.
                seen_uids.append(event["uid"])
                log.warning(
                    "ical_block_summary_kept_existing_stay apartment_id=%s reservation_id=%s",
                    feed["apartment_id"],
                    blocked["id"],
                )
            continue
        if event.get("is_cancelled"):
            if _cancel_existing_stay(feed["apartment_id"], event["uid"], event["date_from"], now, stats):
                # Still alive until the send is resolved: the sweep below must
                # not cancel it, and the digest must not be stored.
                seen_uids.append(event["uid"])
                deferred_in_flight = True
            continue
        seen_uids.append(event["uid"])
        if event.get("recurring"):
            recurring_uids.append(event["uid"])
        existing = _existing_reservation(feed["apartment_id"], event, now)
        payload = {
            "date_from": event["date_from"],
            "date_to": event["date_to"],
            "summary": event["summary"] or event["name_hint"] or None,
            "reservation_url": event["reservation_url"],
            "phone_last4": event["phone_last4"],
            "ical_feed_id": feed["id"],
            "updated_at": now,
        }
        if existing:
            # A host decision to ignore a range is never undone by a re-sync.
            if existing["status"] == "ignored":
                continue
            dates_changed = (
                existing["date_from"] != event["date_from"]
                or existing["date_to"] != event["date_to"]
            )
            move = None
            if dates_changed and _send_in_flight(existing["id"]):
                # Keep the stored window until the send is resolved. Applying
                # the feed now would desync the house book from what went to
                # the police; storing the new digest would also skip the next
                # poll, so the move would never land.
                payload["date_from"] = existing["date_from"]
                payload["date_to"] = existing["date_to"]
                dates_changed = False
                deferred_in_flight = True
                log.warning(
                    "ical_dates_deferred_in_flight apartment_id=%s reservation_id=%s "
                    "stored=%s..%s calendar=%s..%s",
                    feed["apartment_id"],
                    existing["id"],
                    existing["date_from"],
                    existing["date_to"],
                    event["date_from"],
                    event["date_to"],
                )
            changed = {
                k: v
                for k, v in payload.items()
                if k != "updated_at" and (existing[k] if k in existing.keys() else None) != v
            }
            if existing["status"] == "cancelled":
                changed["status"] = "active"
            if changed:
                changed["updated_at"] = now
                applied = False
                if dates_changed:
                    move = {
                        "apartment_id": feed["apartment_id"],
                        "new_from": event["date_from"],
                        "new_to": event["date_to"],
                    }
                    applied = _update_reservation_unless_claimed(existing, changed, move)
                    if not applied:
                        # A claim landed after the pre-check: keep the stored
                        # dates and let the next poll retry the move.
                        for key in ("date_from", "date_to"):
                            changed.pop(key, None)
                        dates_changed = False
                        deferred_in_flight = True
                        log.warning(
                            "%s apartment_id=%s reservation_id=%s "
                            "stored=%s..%s calendar=%s..%s",
                            "ical_dates_deferred_changed"
                            if move.get("reason") == "changed"
                            else "ical_dates_deferred_in_flight",
                            feed["apartment_id"],
                            existing["id"],
                            existing["date_from"],
                            existing["date_to"],
                            event["date_from"],
                            event["date_to"],
                        )
                if not applied and set(changed) - {"updated_at"}:
                    db.update("reservation", existing["id"], changed)
                    applied = True
                if applied:
                    stats["updated"] += 1
            if existing["status"] == "cancelled":
                # The stay is back, so the cancellation was wrong (or the room
                # was rebooked). Cancelling closed guest access; reopen it so
                # the guests can still reach their forms. A guest who had
                # already claimed is not restored - cancelling destroyed their
                # link - so the host still has to resend the invitation.
                if _reopen_guest_access(existing["id"]):
                    log.info(
                        "ical_revival_reopened_guest_access apartment_id=%s reservation_id=%s",
                        feed["apartment_id"],
                        existing["id"],
                    )
            if dates_changed:
                moved = move["moved"] if move else 0
                if moved:
                    log.info(
                        "ical_dates_moved_guests apartment_id=%s reservation_id=%s guests=%s",
                        feed["apartment_id"],
                        existing["id"],
                        moved,
                    )
                reported = db.query_one(
                    "SELECT COUNT(*) AS n FROM guest "
                    "WHERE reservation_id = ? AND submit_state = ?",
                    (existing["id"], reporting.SENT),
                )
                if reported and reported["n"]:
                    # [F5] A sent guest keeps the dates that were filed - that
                    # is deliberate, they are evidence - so the register now
                    # holds a stay that has since moved. Only the host can
                    # decide whether to correct and resend or to cancel it.
                    alerts.raise_alert(
                        "warning",
                        "moved_after_report",
                        f"A stay reported to the police for {existing['date_from']} to "
                        f"{existing['date_to']} has moved in the calendar to "
                        f"{event['date_from']} to {event['date_to']}.",
                        f"{reported['n']} filed guest record(s) still carry the old dates. "
                        "Check the booking, correct the guest's dates and resend.",
                        dedupe_key=f"moved_after_report:{existing['id']}",
                        apartment_id=feed["apartment_id"],
                        reservation_id=existing["id"],
                    )
                    log.warning(
                        "ical_moved_after_report apartment_id=%s reservation_id=%s guests=%s",
                        feed["apartment_id"],
                        existing["id"],
                        reported["n"],
                    )
            if event["guest_email"] and not existing["guest_email"]:
                db.update("reservation", existing["id"], {"guest_email": event["guest_email"]})
        else:
            db.insert(
                "reservation",
                {
                    "apartment_id": feed["apartment_id"],
                    "ical_feed_id": feed["id"],
                    "source": platform,
                    "uid": event["uid"],
                    "date_from": event["date_from"],
                    "date_to": event["date_to"],
                    "summary": payload["summary"],
                    "reservation_url": event["reservation_url"],
                    "phone_last4": event["phone_last4"],
                    "guest_email": event["guest_email"],
                    "status": "active",
                    "created_at": now,
                    "updated_at": now,
                },
            )
            stats["created"] += 1

    _report_import_limits(feed, duplicate_uids, recurring_uids, events)

    # A future stay that has vanished from the feed was cancelled upstream.
    # Past stays are left alone: they may already be reported to the police.
    cutoff = deadlines.local_now().date().isoformat()
    candidates = db.query(
        "SELECT id, uid, date_from FROM reservation "
        "WHERE apartment_id = ? AND ical_feed_id = ? AND status = 'active' AND date_from >= ?",
        (feed["apartment_id"], feed["id"], cutoff),
    )
    # A feed that suddenly returns a fraction of what is stored is far more
    # likely to be broken than to mean nine guests cancelled at once, so the
    # cancellation sweep waits until the feed is trusted again. The count is of
    # stored stays the feed returned, not of events: a feed that answers with
    # the same number of *different* UIDs - a rotated listing, another
    # property's calendar - used to clear the bar and cancel every stay here.
    returned_stays = {row["uid"] for row in candidates} & set(seen_uids)
    if candidates and len(returned_stays) < FEED_COMPLETENESS_THRESHOLD * len(candidates):
        db.update(
            "ical_feed",
            feed["id"],
            {"last_sync_at": now, "last_status": "suspect", "last_error": None, **read},
        )
        alerts.raise_alert(
            "warning",
            "feed_incomplete",
            host_i18n.translate(
                host_i18n.DEFAULT_LANGUAGE,
                "notification.feed_incomplete.title",
                property=feed["own_name"] or feed["label"] or feed["id"],
            ),
            host_i18n.translate(
                host_i18n.DEFAULT_LANGUAGE, "notification.reason.feed_incomplete"
            ),
            dedupe_key=f"feed_incomplete:{feed['id']}",
            apartment_id=feed["apartment_id"],
        )
        log.warning(
            "ical_incomplete_feed_retained apartment_id=%s feed_id=%s retained_stays=%s returned_events=%s matched_stays=%s",
            feed["apartment_id"],
            feed["id"],
            len(candidates),
            len(seen_uids),
            len(returned_stays),
        )
        return stats
    alerts.resolve(f"feed_incomplete:{feed['id']}")
    for row in candidates:
        if row["uid"] in seen_uids:
            continue
        reported = db.query_one(
            "SELECT COUNT(*) AS n FROM guest WHERE reservation_id = ? AND submit_state = ?",
            (row["id"], reporting.SENT),
        )
        if reported and reported["n"]:
            alerts.raise_alert(
                "warning",
                "cancelled_after_report",
                f"A stay from {row['date_from']} disappeared from the calendar after it had "
                "already been reported to the police.",
                "Check whether the booking was cancelled or merely moved.",
                dedupe_key=f"cancelled_after_report:{row['id']}",
                apartment_id=feed["apartment_id"],
                reservation_id=row["id"],
                params={"date": row["date_from"], "variant": "disappeared"},
            )
            continue
        if _running_defers_cancel(row["id"]) or not _cancel_reservation_unless_claimed(
            row["id"], now
        ):
            deferred_in_flight = True
            log.warning(
                "ical_cancel_deferred_in_flight apartment_id=%s reservation_id=%s",
                feed["apartment_id"],
                row["id"],
            )
            continue
        from . import claim as stay_claim

        stay_claim.expire_on_cancel(row)
        _alert_if_filing_in_doubt(row, feed["apartment_id"])
        _warn_if_guests_registered(row, feed["apartment_id"], "disappeared")
        stats["cancelled"] += 1

    feed_update = {"last_sync_at": now, "last_status": "ok", "last_error": None, **read}
    if deferred_in_flight:
        # Do not store the new digest or validators: the next poll must
        # reconcile again once the send is resolved, or the date move is lost.
        feed_update.pop("body_sha256", None)
        feed_update.pop("etag", None)
        feed_update.pop("last_modified", None)
    db.update("ical_feed", feed["id"], feed_update)
    return stats


_SYNC_MAX_WORKERS = 6


def sync_owner_if_stale(owner_user_id: Optional[int]) -> int:
    """0423: re-read an owner's calendars when they open the app.

    A booking made since the hourly poll should be there when the host looks.
    Only calendars not checked for ``ICAL_OPEN_SYNC_MINUTES`` are read, and each
    is claimed with one conditional UPDATE so two workers (or a quick reload)
    never read the same calendar twice. Returns how many calendars were read.
    """
    minutes = config.ICAL_OPEN_SYNC_MINUTES
    if minutes <= 0:
        return 0
    now = db.utcnow()
    cutoff = (datetime.fromisoformat(now) - timedelta(minutes=minutes)).isoformat()
    feeds = db.query(
        "SELECT f.* FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id "
        f"WHERE f.active = 1 AND a.active = 1 AND {db.null_safe_eq('a.owner_user_id')} "
        "AND (f.last_checked_at IS NULL OR f.last_checked_at < ?)",
        (owner_user_id, cutoff),
    )
    claimed_feeds = []
    paused: Dict[int, bool] = {}
    for feed in feeds:
        if import_paused(int(feed["apartment_id"]), paused):
            continue
        claimed = db.execute_rowcount(
            "UPDATE ical_feed SET last_checked_at = ? "
            "WHERE id = ? AND (last_checked_at IS NULL OR last_checked_at < ?)",
            (now, feed["id"], cutoff),
        )
        if not claimed:
            continue
        claimed_feeds.append(feed)

    def _run_open_sync(feed) -> None:
        try:
            sync_feed(feed)
        except Exception as exc:  # noqa: BLE001 - one feed must not stop the rest
            log.exception("ical open-sync feed %s failed", feed["id"])
            _record_feed_failure(feed, exc, db.utcnow())

    if claimed_feeds:
        with ThreadPoolExecutor(max_workers=min(_SYNC_MAX_WORKERS, len(claimed_feeds))) as pool:
            futures = [
                pool.submit(contextvars.copy_context().run, _run_open_sync, feed)
                for feed in claimed_feeds
            ]
            for future in futures:
                future.result()

    read = len(claimed_feeds)
    if read:
        log.info("ical_open_sync feeds=%s", read)
    return read


def import_paused(apartment_id: int, seen: Dict[int, bool]) -> bool:
    """0415: a paused plan stops calendar import; reporting goes on."""
    from . import billing

    if not billing.enabled():
        return False
    if apartment_id not in seen:
        row = db.query_one("SELECT owner_user_id FROM apartment WHERE id = ?", (apartment_id,))
        owner = row["owner_user_id"] if row else None
        seen[apartment_id] = owner is not None and not billing.entitlements(int(owner)).ical_import
    return seen[apartment_id]


def sync_all(
    apartment_id: Optional[int] = None, owner_user_id: Optional[int] = None
) -> Dict[str, Any]:
    """Sync active feeds, optionally limited to one apartment or owner."""
    if apartment_id:
        feeds = db.query(
            "SELECT * FROM ical_feed WHERE active = 1 AND apartment_id = ?", (apartment_id,)
        )
    else:
        feeds = db.query(
            "SELECT f.* FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id "
            "WHERE f.active = 1 AND a.active = 1 "
            "AND (? IS NULL OR a.owner_user_id = ?)",
            (owner_user_id, owner_user_id),
        )
    # ``changed`` counts feeds whose calendar changed and was parsed again
    # (WP15); with ``feeds`` it gives the changed ratio the perf report prints
    # (WP13). ``not_modified`` and ``unchanged`` are the skipped feeds.
    totals = {
        "feeds": 0, "created": 0, "updated": 0, "cancelled": 0, "errors": 0,
        "not_modified": 0, "unchanged": 0, "changed": 0,
    }
    paused: Dict[int, bool] = {}
    active_feeds = [
        feed for feed in feeds
        if not import_paused(int(feed["apartment_id"]), paused)
    ]

    def _run_sync(feed) -> Dict[str, Any]:
        try:
            return sync_feed(feed)
        except Exception as exc:  # noqa: BLE001 - one feed must not stop the rest
            log.exception("ical feed %s failed", feed["id"])
            # The reconciliation died, so this feed did not import anything.
            # Saying so is what stops a crashed sync from looking healthy.
            _record_feed_failure(feed, exc, db.utcnow())
            return {"error": str(exc)}

    results: List[Dict[str, Any]] = []
    if active_feeds:
        with ThreadPoolExecutor(max_workers=min(_SYNC_MAX_WORKERS, len(active_feeds))) as pool:
            futures = [
                pool.submit(contextvars.copy_context().run, _run_sync, feed)
                for feed in active_feeds
            ]
            results = [future.result() for future in futures]

    for stats in results:
        totals["feeds"] += 1
        if stats.get("error"):
            totals["errors"] += 1
            continue
        for key in ("created", "updated", "cancelled"):
            totals[key] += stats.get(key, 0)
        outcome = stats.get("outcome", "changed")
        totals[outcome if outcome in ("not_modified", "unchanged") else "changed"] += 1
    db.set_setting("last_ical_sync", db.utcnow())
    log.info(
        "ical_sync_run feeds=%s not_modified=%s unchanged=%s changed=%s errors=%s",
        totals["feeds"], totals["not_modified"], totals["unchanged"], totals["changed"],
        totals["errors"],
    )
    return totals
