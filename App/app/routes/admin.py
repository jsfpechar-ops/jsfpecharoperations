"""Host-facing pages: legal entities, apartments and feeds, stays and guests.

The routes that answer with JSON, with a download, or that belong to first-run
onboarding live in ``routes/api.py``, ``routes/exports.py`` and
``routes/onboarding.py``. This router includes them, so the host POST
protection and the registered paths are exactly what they were.
"""

from __future__ import annotations

import base64
import json
import logging
import re
import secrets
import time
from datetime import date, timedelta
from typing import Any, Dict, List, Optional
from urllib.parse import parse_qsl, quote, unquote, urlencode, urlparse, urlsplit, urlunsplit

from fastapi import APIRouter, Depends, HTTPException, Request
from fastapi.responses import JSONResponse, RedirectResponse, Response
from starlette.background import BackgroundTask
from starlette.concurrency import run_in_threadpool
from starlette.datastructures import FormData, UploadFile

from .. import (
    access,
    ai,
    alerts,
    ares,
    auth,
    celebrations,
    codelists,
    config,
    contact_phone,
    db,
    deadlines,
    demo,
    door_codes,
    guest_slug,
    havel,
    host_i18n,
    housebook,
    icalsync,
    invoices,
    mail,
    passkeys,
    push,
    passport_photos,
    payments,
    property_health,
    police_check,
    police_letter,
    property_setup,
    rate_limit,
    reporting,
    claim,
    security,
    signup,
    stay_fee,
    stay_fee_auto,
    guest_mail_pref,
    ttlock,
    validation,
    welcome_back,
)
from .. import ruian as ruian_lookup  # 0884
from ..templating import render
from .guest_guide import leon_card_state as _leon_card_state  # 0396
from ..ubyport.client import UbyportAuthError, UbyportError, UbyportTransportError
from . import admin_accounts, api, dashboard_calendar, exports, guest, onboarding, privacy_requests
from . import passkeys as passkey_routes
from . import push as push_routes
from . import signup as signup_routes
from . import stay_fees as stay_fee_routes
from .admin_helpers import back as _back
from .admin_helpers import flash as _flash
from .admin_helpers import flash_plural as _flash_plural
from .admin_helpers import form_str as _form_str
from .admin_helpers import guest_form_payload as _guest_form_payload
from .admin_helpers import host_text as _host_text
from .admin_helpers import kept_signature as _kept_signature
from .admin_helpers import plural_param as _plural_param
from .admin_helpers import query_date as _query_date
from .admin_helpers import query_int as _query_int

log = logging.getLogger("ubyhost.admin")

router = APIRouter(dependencies=[Depends(security.protect_host_post)])
router.include_router(admin_accounts.router)
router.include_router(dashboard_calendar.router)
router.include_router(passkey_routes.router)
router.include_router(push_routes.router)
router.include_router(api.router)
router.include_router(onboarding.router)
router.include_router(signup_routes.router)


# --- helpers -------------------------------------------------------------

# A house book with years of history is still well under a megabyte, so this
# is generous for a real import and stops an upload from being read whole into
# memory.

_PRAGUE_TZ_OFFSETS_MS = frozenset({3_600_000, 7_200_000})


def _lock_tz_wrong(offset) -> bool:
    """0211: TTLock reports Prague as UTC+1 or, in summer time, UTC+2; anything else is wrong."""
    if offset is None:
        return False
    try:
        return int(offset) not in _PRAGUE_TZ_OFFSETS_MS
    except (TypeError, ValueError):
        return False


def _properties_using_lock(owner_id, lock_id: str, except_apartment_id: Optional[int] = None) -> List[str]:
    """Names of the owner's other properties that already send codes on this lock."""
    rows = db.query(
        f"SELECT id, internal_name FROM apartment WHERE {db.null_safe_eq('owner_user_id')} "
        "AND lock_provider = 'ttlock' AND lock_id = ?",
        (owner_id, lock_id),
    )
    return [
        row["internal_name"] or f"#{row['id']}"
        for row in rows
        if except_apartment_id is None or int(row["id"]) != int(except_apartment_id)
    ]


def _hour_or_none(raw: Any) -> Optional[int]:
    """0397: a posted hour as 0..23, or None when blank or not an hour."""
    try:
        value = int(raw)
    except (TypeError, ValueError):
        return None
    return value if 0 <= value <= 23 else None


def _door_code_hours_overlap(
    checkin_hour: Optional[int], checkout_hour: Optional[int]
) -> bool:
    if checkin_hour is None or checkout_hour is None:
        return False
    needed = 2 * config.DOOR_CODE_BUFFER_HOURS
    if checkin_hour >= checkout_hour:
        gap = checkin_hour - checkout_hour
    else:
        gap = (24 - checkout_hour) + checkin_hour
    return gap < needed


def _ensure_apartment_pin(apartment):
    """Backfill a PIN for apartments created before PIN support existed."""
    if apartment and not apartment["permalink_pin"]:
        pin = auth.new_permalink_pin()
        db.update("apartment", apartment["id"], {"permalink_pin": pin})
        return db.query_one("SELECT * FROM apartment WHERE id = ?", (apartment["id"],))
    return apartment


def _safe_return_to(request: Request, default: str) -> str:
    """Accept only local paths so breadcrumbs can preserve list state safely."""
    return security.safe_local_path(request.query_params.get("return_to"), default)


def _property_back_href(request: Request, apartment_id: int) -> str:
    back = _safe_return_to(request, "/apartments")
    path = back.split("?", 1)[0]
    if path.startswith("/stay-fees/") and path != f"/stay-fees/{apartment_id}":
        return "/apartments"
    return back


def _smart_locks_return_to(value: str) -> str:
    path = security.safe_local_path(value, "/smart-locks")
    if path == "/smart-locks" or path.startswith("/apartments/"):
        return path
    return "/smart-locks"


# 0090: lock feedback lands on the section it is about, not the page top.
# Forms post a constrained section name; never a path or hash from the client.
_SMART_LOCK_SECTIONS = {
    "how": "smart-locks-how",
    "share": "smart-locks-share",
    "add-more": "smart-locks-add-more",
    "list": "smart-locks-list",
}


def _lock_tab_url(request: Request, return_to: str, anchor: str) -> str:
    """0195: lock feedback lands on a Door lock tab: the named own property, else the first active one."""
    own = _lock_property_return(request, return_to)
    if own:
        return f"{own.split('#', 1)[0]}#sec-lock"
    first = next((row for row in access.apartments(request) if row["active"]), None)
    if first is None:
        return "/apartments"
    return f"/apartments/{first['id']}?view=settings&section=lock#{anchor}"


def _smart_locks_url(request: Request, return_to: str, section: str) -> str:
    """The property's Door lock tab at a real section (0195)."""
    anchor = _SMART_LOCK_SECTIONS.get(section, "smart-locks-how")
    return _lock_tab_url(request, return_to, anchor)


def _smart_locks_section(form, has_locks: bool) -> str:
    """Where a refresh came from: the posted section if it is a known one."""
    section = _form_str(form, "section")
    if section in ("share", "add-more", "list"):
        return section
    return "list" if has_locks else "share"


def _lock_property_return(request: Request, return_to: str) -> Optional[str]:
    """The property's Door lock settings when return_to names the host's own property."""
    path = return_to.split("#", 1)[0].split("?", 1)[0]
    match = re.fullmatch(r"/apartments/(\d+)(/setup/door_lock)?", path)
    if not match:
        return None
    apartment_id = int(match.group(1))
    if not access.apartment(request, apartment_id):
        return None
    # 0884: the wizard has no lock step; an old wizard return_to lands on the lock settings.
    return f"/apartments/{apartment_id}?view=settings&section=lock&sec=lock#sec-lock"


def _apartment_with_secret(apartment) -> Dict[str, Any]:
    data = dict(apartment)
    data["uby_ws_password"] = db.decrypt_secret(apartment["uby_ws_password_enc"])
    return data


def _apartment_issues(apartment) -> List[validation.Issue]:
    return validation.validate_apartment(_apartment_with_secret(apartment))


# The property form has two jobs, so the readiness checklist has two lists. The
# reporting list is exactly the fields validate_apartment() calls errors: the
# invoice fields are optional by design and must never be counted here.
_READINESS_REPORT_FIELDS = (
    ("idub", "uby_idub", "ubyport"),
    ("mark", "uby_mark", "ubyport"),
    ("facility_name", "uby_name", "ubyport"),
    ("house_no", "addr_house_no", "address"),
    ("zip", "addr_zip", "address"),
    ("obec", "addr_obec", "address"),
    ("ws_user", "uby_ws_user", "ubyport"),
    ("password", "uby_ws_password", "ubyport"),
)

_MORE_OPTIONS_FIELDS = frozenset(
    {
        "data_controller_entity_id",
        "automation_mode",
        "submit_after_hours",
        "default_purpose",
        "permalink_pin",
        "permalink_window_days",
        "permalink_reachback_days",
        "passport_photo_policy",
        "ocr_scan",
        "label",
        "own_name",
    }
)


def _more_options_open(request: Request, issues, readiness=None) -> bool:
    """Whether advanced property fields should render inside an open <details>."""
    if request.query_params.get("open_more") == "1":
        return True
    missing = {issue.field for issue in validation.errors_only(issues)}
    if missing & _MORE_OPTIONS_FIELDS:
        return True
    if readiness:
        for item in readiness.get("invite", []):
            if item.get("key") == "controller" and not item.get("done"):
                return True
    return False


def _readiness(
    apartment, entities, issues, has_stays: bool, *, invite: bool = True
) -> Dict[str, Any]:
    """What still stands between this property and its two jobs.

    Every item carries the anchor of the field that answers it, so the checklist
    is a set of links rather than a paragraph. Reporting items also carry their
    own validation message, which is what the run-on banner used to say.
    """
    by_field: Dict[str, str] = {}
    for issue in validation.errors_only(issues):
        by_field.setdefault(issue.field, issue.message)
    invite_items = []
    if invite:
        entity = next((e for e in entities if e["id"] == apartment["legal_entity_id"]), None)
        invite_items = [
            {
                "key": "name",
                "anchor": "basics",
                "done": bool((apartment["internal_name"] or "").strip()),
            },
            {
                "key": "operator",
                "anchor": "basics",
                "done": bool(entity and (entity["contact_email"] or "").strip()),
            },
            {
                "key": "controller",
                "anchor": "basics",
                "done": guest.controller_complete(apartment),
            },
            {"key": "stays", "anchor": "calendars", "done": has_stays},
        ]
    report = [
        {
            "key": key,
            "anchor": anchor,
            "done": field not in by_field,
            "message": by_field.get(field),
        }
        for key, field, anchor in _READINESS_REPORT_FIELDS
    ]
    return {
        "invite": invite_items,
        "report": report,
        "invite_ready": all(item["done"] for item in invite_items),
    }


def _missing_report_labels(request: Request, issues) -> List[str]:
    """The names of the reporting fields this property still lacks.

    The save confirmation lists them by name, in the same order as the
    readiness checklist, so the flash and the checklist on the page agree.
    """
    missing = {issue.field for issue in validation.errors_only(issues)}
    return [
        _host_text(request, f"apartment.form.readiness.item.{key}")
        for key, field, _anchor in _READINESS_REPORT_FIELDS
        if field in missing
    ]


def _form_return_to(form, default: str, *, keep_fragment: bool = False) -> str:
    raw = _form_str(form, "return_to")
    if not raw:
        return default
    fragment = urlsplit(raw).fragment
    path = security.safe_local_path(raw, "")
    if not path:
        # Stays list used to quote return_to for use in links; archive posts still work.
        path = security.safe_local_path(unquote(raw), "")
    if not path:
        return default
    if keep_fragment and fragment and re.fullmatch(r"[\w-]+", fragment):
        return f"{path}#{fragment}"
    return path


def _redirect_path_from_referer(request: Request, default: str = "/") -> str:
    """Use only the path (and query) from Referer when it targets this host."""
    referer = (request.headers.get("referer") or "").strip()
    if not referer:
        return default
    parsed = urlparse(referer)
    site_host = (request.headers.get("host") or "").split(":", 1)[0].lower()
    ref_host = (parsed.hostname or "").lower()
    if not site_host or ref_host != site_host:
        return default
    path = parsed.path or default
    if not path.startswith("/") or path.startswith("//"):
        return default
    if parsed.query:
        return f"{path}?{parsed.query}"
    return path


def _with_undo(return_to: str, reservation_id: int) -> str:
    """return_to plus the query that makes base.html show the stay Undo toast."""
    parts = urlsplit(return_to)
    query = [
        (key, value)
        for key, value in parse_qsl(parts.query, keep_blank_values=True)
        if key not in ("undo_stay", "undo_return", "msg", "err")
    ]
    clean = urlunsplit(("", "", parts.path, urlencode(query), ""))
    query += [("undo_stay", str(reservation_id)), ("undo_return", clean)]
    return urlunsplit(("", "", parts.path, urlencode(query), ""))


def _form_int(form, key: str) -> Optional[int]:
    raw = _form_str(form, key)
    try:
        return int(raw) if raw else None
    except ValueError:
        return None


def _valid_property_operator(request: Request, entity_id: Optional[int]) -> bool:
    if not entity_id:
        return False
    entity = access.entity(request, entity_id)
    return bool(entity and not entity["archived_at"])


def _property_operator_error(request: Request, form, payload: Dict[str, Any]) -> Optional[str]:
    """The i18n key that rejects the submitted operator/controller, or None.

    A property always has an operator (0088). Missing, malformed, archived and
    another host's IDs all read the same: the host has to choose one of theirs.
    A separate guest data controller, when submitted, passes the same check.
    """
    if not _valid_property_operator(request, payload.get("legal_entity_id")):
        if not access.entities(request):
            return "apartment.form.operator.add_first"
        return "apartment.form.operator.required"
    raw_controller = _form_str(form, "data_controller_entity_id")
    if raw_controller:
        controller_id = payload.get("data_controller_entity_id")
        if not _valid_property_operator(request, controller_id):
            return "flash.error.no_such_controller"
    return None


def _property_draft(form) -> Dict[str, Any]:
    """What the host typed, to render again when a save is refused.

    Passwords are never echoed back into the page.
    """
    draft: Dict[str, Any] = {field: _form_str(form, field) for field in APARTMENT_TEXT_FIELDS}
    draft["legal_entity_id"] = _form_int(form, "legal_entity_id")
    draft["data_controller_entity_id"] = _form_int(form, "data_controller_entity_id")
    return draft


# --- dashboard -----------------------------------------------------------


def _with_calendar_refresh(request: Request, response):
    """0423: opening the app re-reads stale calendars after the page is sent."""
    if config.ICAL_OPEN_SYNC_MINUTES > 0 and response.background is None:
        response.background = BackgroundTask(icalsync.sync_owner_if_stale, access.owner_id(request))
    return response


def _key_rows(rows, today):
    """0765: phone Today lists every active stay from the day before check-in to 3 days after it."""
    tomorrow = (today + timedelta(days=1)).isoformat()
    today_s = today.isoformat()
    window_start = (today - timedelta(days=3)).isoformat()
    out = []
    for row in rows:
        reservation = row["reservation"]
        if reservation["status"] != "active":
            continue
        date_from = str(reservation["date_from"])[:10]
        date_to = str(reservation["date_to"])[:10]
        if not (window_start <= date_from <= tomorrow or date_to == today_s):
            continue
        if date_from == tomorrow:
            kind = "tomorrow"
        elif date_from == today_s:
            kind = "today"
        elif date_to == today_s:
            kind = "leaves"
        else:
            kind = "arrived"
        out.append(dict(row, nights=_today_nights(reservation), key_kind=kind))
    return sorted(out, key=lambda row: str(row["reservation"]["date_from"])[:10])


@router.get("/")
def dashboard(request: Request):
    if not auth.current_user(request):
        app_host = urlsplit(config.APP_BASE_URL).hostname
        public_host = urlsplit(config.PUBLIC_BASE_URL).hostname
        if app_host and app_host != public_host and request.url.hostname == app_host:
            # Render the existing auth form here; keep the app's address at /.
            response = admin_accounts.login_form(request)
            response.headers["X-Robots-Tag"] = "noindex, nofollow"
            return response
        return render(
            request,
            "landing.html",
            {"show_nav": False, "open_alerts": [], **signup.public_context(request)},
        )
    guard = auth.require_login(request)
    if guard:
        return guard
    owner_user_id = access.owner_id(request)
    apartments = access.apartments(request)
    today = deadlines.local_now().date()
    # 0275: one welcome-back line after two weeks away.
    account = auth.current_user(request)
    user_id = account["id"] if account else None
    # One settings read for welcome back and the last calendar sync (query budget).
    settings = db.get_settings((*welcome_back.keys_for(user_id), "last_ical_sync") if user_id else ("last_ical_sync",))
    welcome = welcome_back.check(user_id, owner_user_id, today, settings)
    rows = reporting.dashboard_rows(
        days_ahead=30, owner_user_id=owner_user_id, apartments=apartments, overview=True
    )
    queue = reporting.queue_groups(rows)
    counts = reporting.queue_counts(rows, queue)
    displayed_groups, additional_action_count = reporting.dashboard_display_groups(queue, today=today)
    missing_report_rows = []
    for apartment in apartments:
        if not apartment["active"]:
            continue
        issues = _apartment_issues(apartment)
        readiness = _readiness(apartment, [], issues, False, invite=False)
        pending = [item for item in readiness["report"] if not item["done"]]
        if pending:
            missing_report_rows.append({"apartment": apartment, "missing": pending})
    missing_report_display = missing_report_rows[:5]
    missing_report_more = max(0, len(missing_report_rows) - len(missing_report_display))
    # dashboard_rows() is already sorted by legal urgency, so the first row that
    # needs work is the one thing worth putting at the top of the page.
    focus = next(iter(queue["needs_action"]), None) or next(iter(queue["waiting"]), None)
    # Without a feed there is nothing to sync, so the page must offer "connect a
    # calendar" instead of "update calendars".
    feed_count = int(
        db.query_one(
            "SELECT COUNT(*) AS n FROM ical_feed f "
            "JOIN apartment a ON a.id = f.apartment_id "
            f"WHERE {db.null_safe_eq('a.owner_user_id')} AND a.archived_at IS NULL AND f.active = 1",
            (owner_user_id,),
        )["n"]
    )
    milestone, sent_count, minutes_saved = celebrations.celebration_context(owner_user_id)
    return _with_calendar_refresh(request, render(
        request,
        "dashboard.html",
        {
            "rows": rows,
            "focus": focus,
            "queue_groups": {
                **displayed_groups,
            },
            "counts": counts,
            "additional_action_count": additional_action_count,
            "today": today,
            "apartments": apartments,
            "feed_count": feed_count,
            "missing_report_display": missing_report_display,
            "missing_report_more": missing_report_more,
            # 0241: "What needs you" reads every property and every bucket.
            "missing_report_rows": missing_report_rows,
            "needs_you_queue": queue,
            "last_sync": settings.get("last_ical_sync"),
            "demo_loaded": any(demo.is_demo_apartment(apartment) for apartment in apartments),
            "celebration_milestone": milestone,
            "sent_guest_count": sent_count,
            "minutes_saved": minutes_saved,
            "welcome_back": welcome,
            "month_summary": reporting.month_summary(owner_user_id, today),
            # 0706: 14-day grid for the overview calendar, built server-side.
            "cal_days": [today + timedelta(days=i) for i in range(14)],
            "cal_rows": _overview_calendar_rows(owner_user_id, apartments, today, host_i18n.lang_from_request(request)),
            "cal_view": any(k.startswith("cal_") for k in request.query_params),
            # 0520: stays that arrive or leave today, for the "Today" table.
            "today_rows": [
                dict(row, nights=_today_nights(row["reservation"]))
                for row in rows
                if today.isoformat() in (str(row["reservation"]["date_from"])[:10], str(row["reservation"]["date_to"])[:10])
            ],
            # 0765: phone Today lists every stay in the check-in window, with its kind.
            "key_rows": _key_rows(rows, today),
            # 0729/0765: the first stay after tomorrow, shown when the window is empty.
            "next_arrival": min(
                (row for row in rows if str(row["reservation"]["date_from"])[:10] > (today + timedelta(days=1)).isoformat()),
                key=lambda row: str(row["reservation"]["date_from"])[:10],
                default=None,
            ),
        },
    ))


_OVERVIEW_SOURCE_NAMES = {"airbnb": "Airbnb", "booking": "Booking"}


def _overview_calendar_rows(owner_user_id, apartments, today, lang) -> list:
    """0706: one row per active apartment for the overview's 14-day grid (grid columns 2-15)."""
    events = dashboard_calendar.events(owner_user_id, today, today + timedelta(days=14))
    rows = []
    for apartment in apartments:
        if not apartment["active"]:
            continue
        bars = []
        placed = []
        for event in events:
            if event["propertyId"] != apartment["id"]:
                continue
            start = date.fromisoformat(str(event["start"])[:10])
            stop = date.fromisoformat(str(event["end"])[:10])
            col_start = 2 + max(0, (start - today).days)
            col_end = 2 + min(14, (stop - today).days)
            if col_end <= col_start:
                continue
            tone = event["tone"]
            if tone in ("action", "ready", "overdue"):
                css = "b-warn"
            elif start <= today < stop:
                css = "b-now"
            else:
                css = "b-grey"
            overdue = tone == "overdue"
            source = str(event["source"] or "").lower()
            source_label = _OVERVIEW_SOURCE_NAMES.get(source, "")
            raw_label = (event["label"] or "").strip()
            blocked = bool(re.match(r"^(?:[!⚠]\s*)?(?:closed(?:\s*[-–]\s*not available)?|not available|airbnb\s*\(not available\)|blocked|unavailable|reserved|booked|reservation|rezervováno|rezervace)$", raw_label, re.IGNORECASE))
            if blocked:
                if re.search(r"closed|not available|blocked|unavailable", raw_label, re.IGNORECASE):
                    css = "b-grey"  # a host block is never "in house"; a reserved placeholder is a real stay and keeps its tone
                label = host_i18n.translate(lang, "calendar.booked")  # one neutral label for every placeholder; the source shows as the logo
            else:
                label = raw_label or host_i18n.translate(lang, "calendar.kind_stay")
            guests = int(event.get("guests") or 0)
            if guests > 0:
                label = f"{label} · {guests}" if label else f"· {guests}"
            title = f"{source_label} · {label}" if source_label else (label or host_i18n.translate(lang, "calendar.kind_stay"))
            placed.append((col_start, col_end, {"css": css, "col_start": col_start, "col_end": col_end, "overdue": overdue, "label": label, "title": title, "url": event["url"], "source": source, "source_label": source_label}))
        # 0707: greedy lanes, so stays that overlap in one property row do not overlap visually.
        lane_ends: list[int] = []
        for col_start, col_end, bar in sorted(placed, key=lambda item: item[0]):
            for lane, lane_end in enumerate(lane_ends):
                if lane_end <= col_start:
                    lane_ends[lane] = col_end
                    break
            else:
                lane_ends.append(col_end)
                lane = len(lane_ends) - 1
            bar["row"] = lane + 1
            bars.append(bar)
        rows.append({"name": apartment["internal_name"], "bars": bars})
    return rows


def _today_nights(reservation) -> int:
    """0701: nights of a stay on the Today table (0 when a date is unreadable)."""
    try:
        start = date.fromisoformat(str(reservation["date_from"])[:10])
        end = date.fromisoformat(str(reservation["date_to"])[:10])
    except ValueError:
        return 0
    return max((end - start).days, 0)


@router.get("/guide")
def guide_view(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    user = auth.current_user(request)
    return render(request, "guide.html", {"demo_available": config.UBYPORT_ENV == "mock", "havel_on": ai.enabled_for(havel.FEATURE, user["email"] if user else "")})


# --- guest communication ------------------------------------------------

# /guest-links is kept only because lifecycle e-mails already sent link it
# (0101); it opens the right Settings group, not only an anchor.
def _property_hub_redirect(request: Request) -> RedirectResponse:
    apartments = access.apartments(request)
    if len(apartments) == 1:
        return RedirectResponse(
            f"/apartments/{apartments[0]['id']}?view=settings&section=guests#communication",
            status_code=303,
        )
    # 0078: several (or no) properties land on the Properties summary, never
    # on an arbitrary record.
    return RedirectResponse(f"/apartments#{PROPERTY_SUMMARIES_ANCHOR}", status_code=303)


PROPERTY_SUMMARIES_ANCHOR = "property-summaries"


@router.get("/guest-links")
def guest_links(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    return _property_hub_redirect(request)


def _smart_lock_panel_context(request: Request) -> dict:
    """0190: the door lock account shown as a section on Properties, not a tab."""
    if not ttlock.enabled():
        return {"smart_locks_enabled": False}
    owner_id = access.owner_id(request)
    account = ttlock.account_for(owner_id)
    locks = ttlock.locks_of(account) if account else []
    properties_using: Dict[str, List[str]] = {}
    for lock in locks:
        lock["tz_wrong"] = _lock_tz_wrong(lock.get("tz_offset_ms"))
        names = [
            row["internal_name"]
            for row in db.query(
                f"SELECT internal_name FROM apartment WHERE {db.null_safe_eq('owner_user_id')} "
                "AND lock_provider = 'ttlock' AND lock_id = ?",
                (owner_id, lock["lock_id"]),
            )
        ]
        properties_using[lock["lock_id"]] = names
    return {
        "smart_locks_enabled": True,
        "account": account,
        "receiver": ttlock.receiver_name(account) if account else "",
        "locks": locks,
        "fetched_at": account["locks_fetched_at"] if account else None,
        "reauth": bool(account and account["status"] != "ok"),
        "return_to": "/smart-locks",
        "properties_using": properties_using,
    }


@router.get("/smart-locks")
def smart_locks_page(request: Request):
    """0190: the lock account lives on Properties now; old links land there."""
    guard = auth.require_login(request)
    if guard:
        return guard
    if not ttlock.enabled():
        return _back("/apartments", err=_flash(request, "flash.error.smart_locks_unavailable"))
    # 0195: the lock panel lives on each property's Door lock tab; old links land there.
    anchor = "smart-locks-list" if ttlock.account_for(access.owner_id(request)) else "smart-locks-how"
    return_to = request.query_params.get("return_to") or ""
    return RedirectResponse(
        _lock_tab_url(request, security.safe_local_path(return_to, "/apartments"), anchor),
        status_code=303,
    )


@router.post("/smart-locks/setup")
async def smart_locks_setup(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    if not ttlock.enabled():
        return _back("/apartments", err=_flash(request, "flash.error.smart_locks_unavailable"))
    form = await request.form()
    return_to = _smart_locks_return_to(_form_return_to(form, "/smart-locks"))
    setup_page = _smart_locks_url(request, return_to, "how")
    if _form_str(form, "terms") != "1":
        return _back(setup_page, err=_flash(request, "flash.error.smart_locks_terms"))
    owner_id = access.owner_id(request)
    if rate_limit.blocked("ttlock_setup", f"user:{owner_id}", 5):
        return _back(setup_page, err=_flash(request, "flash.error.smart_locks_rate_limited"))
    rate_limit.record("ttlock_setup", f"user:{owner_id}")
    try:
        await run_in_threadpool(ttlock.create_account, owner_id)
    except ttlock.TTLockError:
        return _back(setup_page, err=_flash(request, "flash.error.smart_locks_failed"))
    db.audit(
        "door_code_terms_accepted",
        f"version={ttlock.DOOR_CODE_TERMS_VERSION}",
    )
    return _back(
        _smart_locks_url(request, return_to, "share"),
        msg=_flash(request, "flash.ok.smart_locks_ready"),
    )


def _default_on_first_lock(owner_id, lock_id: str) -> None:
    """0954: a first connection with one lock turns on door codes for the one
    property that is ready (both times set, never had a lock). Never guesses."""
    rows = db.query(
        "SELECT id FROM apartment WHERE owner_user_id = ? AND lock_provider IS NULL "
        "AND lock_id IS NULL AND checkin_hour IS NOT NULL AND checkout_hour IS NOT NULL",
        (owner_id,),
    )
    if len(rows) != 1:
        return
    apartment_id = rows[0]["id"]
    if _properties_using_lock(owner_id, lock_id, apartment_id):
        return
    db.update("apartment", apartment_id, {"lock_provider": "ttlock", "lock_id": lock_id})
    db.audit("door_codes_on", f"apartment={apartment_id}")


@router.post("/smart-locks/refresh")
async def smart_locks_refresh(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    if not ttlock.enabled():
        return _back("/apartments", err=_flash(request, "flash.error.smart_locks_unavailable"))
    form = await request.form()
    return_to = _smart_locks_return_to(_form_return_to(form, "/smart-locks"))
    owner_id = access.owner_id(request)
    account = ttlock.account_for(owner_id)
    if not account:
        return _back(
            _smart_locks_url(request, return_to, "how"),
            err=_flash(request, "flash.error.smart_locks_missing_account"),
        )
    # Failures stay on the section the host acted in, with the real error.
    here = _smart_locks_url(request, return_to, _smart_locks_section(form, bool(ttlock.locks_of(account))))
    try:
        locks, plain_keys = await run_in_threadpool(ttlock.check_locks, int(account["id"]))
    except ttlock.TTLockError as exc:
        if exc.kind == "budget":
            return _back(here, err=_flash(request, "flash.error.smart_locks_budget"))
        if exc.kind == "reauth":
            return _back(here, err=_flash(request, "flash.error.smart_locks_reauth"))
        return _back(here, err=_flash(request, "flash.error.smart_locks_failed"))
    # No usable lock now means the page shows the sharing steps again.
    share = _smart_locks_url(request, return_to, "share")
    if not locks and plain_keys:
        return _back(share, err=_flash(request, "flash.error.smart_locks_plain_key"), fix="lock_guide")
    if not locks:
        return _back(share, msg=_flash(request, "flash.ok.smart_locks_none_yet"), fix="lock_guide")
    count = len(locks)
    if count == 1:
        _default_on_first_lock(owner_id, locks[0]["lock_id"])
    # Found from a property: back to that property's lock section to choose
    # one. Nothing is assigned or switched on here.
    target = _lock_property_return(request, return_to) or _smart_locks_url(request, return_to, "list")
    return _back(
        target,
        msg=_flash_plural(request, "flash.ok.smart_locks_found", count, count=count),
    )


@router.post("/smart-locks/remove")
async def smart_locks_remove(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    if not ttlock.enabled():
        return _back("/apartments", err=_flash(request, "flash.error.smart_locks_unavailable"))
    form = await request.form()
    return_to = _smart_locks_return_to(_form_return_to(form, "/smart-locks"))
    owner_id = access.owner_id(request)
    account = ttlock.account_for(owner_id)
    if not account:
        return _back(
            _smart_locks_url(request, return_to, "how"),
            err=_flash(request, "flash.error.smart_locks_missing_account"),
        )
    local_only = False
    with db.cursor():
        db.execute(
            f"UPDATE apartment SET lock_provider = NULL "
            f"WHERE {db.null_safe_eq('owner_user_id')}",
            (owner_id,),
        )
    try:
        await run_in_threadpool(ttlock.delete_account, int(account["id"]))
    except ttlock.TTLockError:
        local_only = True
    db.audit("smart_locks_removed", "")
    key = "flash.ok.smart_locks_removed_local" if local_only else "flash.ok.smart_locks_removed"
    return _back(_smart_locks_url(request, return_to, "how"), msg=_flash(request, key))


# --- legal entities ------------------------------------------------------

# 0075: invoice-default normalisation and the ARES lookup live with the
# invoice settings route; the entity editor calls the same functions.
from . import invoices as invoice_routes  # noqa: E402

@router.get("/entities")
def entities(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    edit_entity = None
    edit_id = request.query_params.get("edit")
    if edit_id and edit_id.isdigit():
        edit_entity = access.entity(request, int(edit_id))
    return _entities_page(
        request,
        edit_entity=dict(edit_entity) if edit_entity else None,
        next_path=_entity_next(request.query_params.get("next")),
    )


# --- 0076: the one business editor (Business details + Invoice details) ----

ENTITY_INVOICE_ANCHOR = "entity-invoice"


def _entity_next(raw: Optional[str]) -> str:
    """A safe same-site return path from ``next``, or "" (never an outside URL)."""
    return security.safe_local_path(raw or "", "")


def entity_editor_url(entity_id: int, next_path: str = "", section: str = "") -> str:
    """The canonical editor of one business; ``section="invoice"`` opens Invoice details."""
    query: Dict[str, Any] = {"edit": entity_id}
    if next_path:
        query["next"] = next_path
    url = "/entities?" + urlencode(query, safe="/")
    return url + (f"#{ENTITY_INVOICE_ANCHOR}" if section == "invoice" else "")


def _entity_linked_properties(request: Request, entity_id: int) -> List[Dict[str, Any]]:
    """The host's active properties that use this business (operator or controller)."""
    return db.query(
        "SELECT id, internal_name FROM apartment WHERE "
        "(legal_entity_id = ? OR data_controller_entity_id = ?) AND archived_at IS NULL "
        f"AND {db.null_safe_eq('owner_user_id')} ORDER BY internal_name",
        (entity_id, entity_id, access.owner_id(request)),
    )


def _entities_page(
    request: Request,
    *,
    edit_entity: Optional[Dict[str, Any]] = None,
    new_entity: Optional[Dict[str, Any]] = None,
    signature_preview: Optional[str] = None,
    ares_error: Optional[str] = None,
    ares_note: Optional[str] = None,
    invoice: Optional[Dict[str, Any]] = None,
    next_path: str = "",
    status_code: int = 200,
):
    """The one renderer of entities.html: GET, both ARES rerenders and 422s.

    ``invoice`` is the Invoice details state of a rerender (typed values,
    messages); without it the stored values of ``edit_entity`` are shown.
    """
    context = _entities_list_context(request, access.owner_id(request))
    if signature_preview is None:
        signature_preview = (
            db.decrypt_field(edit_entity["signature_png_enc"])
            if edit_entity and edit_entity.get("signature_png_enc")
            else ""
        )
    invoice_state = None
    if edit_entity and not edit_entity.get("archived_at"):
        invoice_state = invoice or {
            "entity": edit_entity,
            **invoice_routes.invoice_bank_view(edit_entity),
        }
    account_user = auth.current_user(request)
    context.update(
        {
            "account_email": (account_user["email"] or "") if account_user else "",
            "edit_entity": edit_entity,
            "new_entity": new_entity,
            "signature_preview": signature_preview,
            "ares_error": ares_error,
            "ares_note": ares_note,
            "invoice": invoice_state,
            "linked_properties": (
                _entity_linked_properties(request, edit_entity["id"]) if edit_entity else []
            ),
            "next_path": next_path,
        }
    )
    return render(request, "entities.html", context, status_code=status_code)


def _invoice_details_response(request: Request, form, entity: Dict[str, Any], *, default_next: str):
    """Save or look up Invoice details from the business editor."""
    next_path = _entity_next(_form_str(form, "next"))
    if form.get("fill_from_register") or form.get("use_register_account"):
        state = invoice_routes.lookup_invoice_details(request, form, entity)
        return _entities_page(request, edit_entity=entity, invoice=state, next_path=next_path)
    refused = invoice_routes.save_invoice_details(request, form, entity)
    if refused:
        return _entities_page(
            request, edit_entity=entity, invoice=refused, next_path=next_path, status_code=422
        )
    return _back(next_path or default_next, msg=_flash(request, "flash.entities.saved"))


@router.post("/entities/{entity_id}/invoice")
async def entity_invoice_details(entity_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    entity = access.entity(request, entity_id)
    if not entity or entity["archived_at"]:
        return _back("/entities", err=_flash(request, "flash.error.no_such_entity"))
    form = await request.form()
    return _invoice_details_response(
        request, form, dict(entity), default_next=entity_editor_url(entity_id, section="invoice")
    )


ENTITY_FIELDS = (
    "name",
    "seat",
    "ico",
    "dic",
    "contact_email",
    "contact_phone",
    "bank_account",
    "bic",
    "registry_entry",
    "invoice_prefix",
)

ENTITY_SIGNATURE_MAX_BYTES = 300 * 1024


def _entity_post_payload(form) -> Dict[str, Any]:
    """Read the operator fields a POST actually carried.

    The short form posts only the core identity fields; anything the form
    omits stays out of the payload, so a partial ``db.update`` keeps the
    stored bank, VAT, registry and numbering values untouched. A value the
    browser posted empty still clears the field, as callers expect.
    """
    payload = {field: _form_str(form, field) for field in ENTITY_FIELDS if field in form}
    if "contact_phone" in form and "contact_phone_country_code" in form:
        payload["contact_phone"] = contact_phone.with_country_code(
            _form_str(form, "contact_phone_country_code"), payload["contact_phone"]
        )
    return payload


def _entity_details_payload(request: Request, payload: Dict[str, Any], form):
    """Normalise the detail fields a POST actually carried.

    Every detail (bank, VAT, registry, numbering) is touched only when the
    form sent it, so the short operator form can update the identity block
    without wiping the stored details.
    """
    ico = (payload.get("ico") or "").strip()
    if ico and not validation.ico_ok(ico):
        return _back(
            "/entities",
            err=host_i18n.translate(
                host_i18n.lang_from_request(request), "entities.ico.invalid"
            ),
        )
    # 0075: the invoice defaults share one normaliser with the Invoice details editor.
    # Entity-editor policy: no three-part account and no BIC derivation.
    detail = invoice_routes.invoice_detail_payload(form)
    if not invoice_routes.apply_account_payload(detail, form, accept_parts=False):
        return _back(
            "/entities",
            err=host_i18n.translate(
                host_i18n.lang_from_request(request), "entities.bank.invalid"
            ),
        )
    payload.update(detail)
    return None


def _drawn_signature(value: str) -> Optional[str]:
    if value.startswith("data:image/png;base64,"):
        image_type = "png"
    elif value.startswith("data:image/jpeg;base64,"):
        image_type = "jpeg"
    else:
        return None
    encoded = value.split(",", 1)[1]
    try:
        content = base64.b64decode(encoded, validate=True)
    except Exception:
        return None
    if image_type == "png":
        if not content.startswith(b"\x89PNG"):
            return None
    elif not content.startswith(b"\xff\xd8\xff"):
        return None
    if len(content) > ENTITY_SIGNATURE_MAX_BYTES:
        return None
    return value


_ENTITY_ARES_FIELDS = ("name", "seat", "dic")


def _entity_form_values(form, base: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    fields = (
        "name",
        "seat",
        "ico",
        "dic",
        "contact_email",
        "contact_phone",
        "signature_name",
    )
    values: Dict[str, Any] = {}
    for field in fields:
        if field in form:
            values[field] = _form_str(form, field)
        elif base:
            values[field] = base.get(field) or ""
        else:
            values[field] = ""
    if "contact_phone" in form and "contact_phone_country_code" in form:
        values["contact_phone"] = contact_phone.with_country_code(
            _form_str(form, "contact_phone_country_code"), values["contact_phone"]
        )
    return values


def _entities_list_context(request: Request, owner_user_id: int) -> Dict[str, Any]:
    rows = db.query(
        "SELECT e.*, (SELECT COUNT(*) FROM apartment a WHERE "
        "a.legal_entity_id = e.id OR a.data_controller_entity_id = e.id) AS apartments "
        f"FROM legal_entity e WHERE {db.null_safe_eq('e.owner_user_id')} AND e.archived_at IS NULL ORDER BY e.name",
        (owner_user_id,),
    )
    archived = db.query(
        "SELECT e.*, (SELECT COUNT(*) FROM apartment a WHERE "
        "a.legal_entity_id = e.id OR a.data_controller_entity_id = e.id) AS apartments "
        f"FROM legal_entity e WHERE {db.null_safe_eq('e.owner_user_id')} AND e.archived_at IS NOT NULL "
        "ORDER BY e.archived_at DESC",
        (owner_user_id,),
    )
    return {"entities": rows, "archived_entities": archived}


async def _entities_ares_rerender(
    request: Request,
    form,
    *,
    edit_entity: Optional[Dict[str, Any]] = None,
):
    owner_user_id = access.owner_id(request)
    lang = host_i18n.lang_from_request(request)
    values = _entity_form_values(form, edit_entity)
    ares_note = None
    ico = (values.get("ico") or "").strip()
    data, ares_error = await run_in_threadpool(
        invoice_routes.register_lookup, owner_user_id, lang, ico
    )
    if data:
        filled = ares.merge_blank(values, data, _ENTITY_ARES_FIELDS)
        ares_note = invoice_routes.register_filled_note(lang, filled)
    signature_preview = _form_str(form, "signature_drawn")
    if not signature_preview and edit_entity and edit_entity.get("signature_png_enc"):
        signature_preview = db.decrypt_field(edit_entity["signature_png_enc"])
    merged_edit = None
    new_entity = None
    if edit_entity:
        merged_edit = dict(edit_entity)
        merged_edit.update(values)
    else:
        new_entity = values
    return _entities_page(
        request,
        edit_entity=merged_edit,
        new_entity=new_entity,
        signature_preview=signature_preview,
        ares_error=ares_error,
        ares_note=ares_note,
        next_path=_entity_next(_form_str(form, "next")),
    )


async def _signature_payload(form) -> Optional[Dict[str, Any]]:
    """Validate and encrypt the optional entity signature fields."""
    payload: Dict[str, Any] = {}
    upload = form.get("signature_file")
    drawn_raw = _form_str(form, "signature_drawn")
    drawn = _drawn_signature(drawn_raw)
    if drawn_raw and drawn is None and not form.get("signature_remove"):
        return None
    if form.get("signature_remove") and not (isinstance(upload, UploadFile) and upload.filename):
        payload["signature_png_enc"] = None
    elif drawn:
        payload["signature_png_enc"] = db.encrypt_field(drawn)
    if isinstance(upload, UploadFile) and upload.filename:
        content = await upload.read(ENTITY_SIGNATURE_MAX_BYTES + 1)
        if len(content) > ENTITY_SIGNATURE_MAX_BYTES:
            return None
        if content.startswith(b"\x89PNG"):
            image_type = "png"
        elif content.startswith(b"\xff\xd8\xff"):
            image_type = "jpeg"
        else:
            return None
        encoded = base64.b64encode(content).decode("ascii")
        payload["signature_png_enc"] = db.encrypt_field(
            f"data:image/{image_type};base64,{encoded}"
        )
    if "signature_name" in form:
        payload["signature_name"] = _form_str(form, "signature_name")[:80].strip() or None
    return payload


def _resolve_controller_alerts(entity_id: int) -> None:
    """Clear the ``controller_missing`` card for any property that is now complete.

    BE-7/G-D9: the guest form is never blocked; the warning is cleared by the
    same save that fixes the identity.
    """
    for apartment in db.query(
        "SELECT * FROM apartment WHERE legal_entity_id = ? OR data_controller_entity_id = ?",
        (entity_id, entity_id),
    ):
        if guest.controller_complete(apartment):
            alerts.resolve(f"controller_missing:{apartment['id']}")


def _reconcile_pay_way_alerts(entity_id: int) -> None:
    """1071: an operator's bank account may have changed; re-check the properties that use it."""
    for apartment in db.query("SELECT id FROM apartment WHERE legal_entity_id = ?", (entity_id,)):
        stay_fee.reconcile_no_pay_way_alert(apartment["id"])


@router.post("/entities")
async def create_entity(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    if form.get("fill_from_register"):
        return await _entities_ares_rerender(request, form)
    payload = _entity_post_payload(form)
    if not payload.get("name"):
        return _back("/entities", err=_flash(request, "flash.error.name_required"))
    bad_details = _entity_details_payload(request, payload, form)
    if bad_details:
        return bad_details
    signature = await _signature_payload(form)
    if signature is None:
        return _back("/entities", err=_flash(request, "flash.entities.signature_invalid"))
    payload.update(signature)
    payload["created_at"] = db.utcnow()
    payload["owner_user_id"] = access.owner_id(request)
    entity_id = db.insert("legal_entity", payload)
    _resolve_controller_alerts(entity_id)
    next_path = _entity_next(_form_str(form, "next"))
    if next_path:
        # 0884: "Fill from register" on the wizard's property step returns there.
        return _back(next_path, msg=_flash(request, "flash.entities.added", name=payload["name"]))
    apartments = access.apartments(request)
    if not apartments:
        return _back(
            f"/apartments/new?legal_entity_id={entity_id}",
            msg=_flash(request, "flash.entities.added_first", name=payload["name"]),
        )
    return _back("/entities", msg=_flash(request, "flash.entities.added", name=payload["name"]))


@router.post("/entities/{entity_id}")
async def update_entity(entity_id: int, request: Request):
    """These details are what guests see as the data controller, so they have
    to be editable without deleting and recreating the entity."""
    guard = auth.require_login(request)
    if guard:
        return guard
    entity = access.entity(request, entity_id)
    if not entity:
        return _back("/entities", err=_flash(request, "flash.error.no_such_entity"))
    form = await request.form()
    if form.get("fill_from_register"):
        return await _entities_ares_rerender(request, form, edit_entity=entity)
    payload = _entity_post_payload(form)
    if not payload.get("name"):
        return _back("/entities", err=_flash(request, "flash.error.name_required"))
    bad_details = _entity_details_payload(request, payload, form)
    if bad_details:
        return bad_details
    signature = await _signature_payload(form)
    if signature is None:
        return _back("/entities", err=_flash(request, "flash.entities.signature_invalid"))
    payload.update(signature)
    db.update("legal_entity", entity_id, payload)
    _resolve_controller_alerts(entity_id)
    _reconcile_pay_way_alerts(entity_id)
    # 0076: back to where the editor was opened from (property, invoice), if any.
    next_path = _entity_next(_form_str(form, "next"))
    return _back(next_path or "/entities", msg=_flash(request, "flash.entities.saved"))


@router.post("/entities/{entity_id}/archive")
def archive_entity(entity_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    entity = access.entity(request, entity_id)
    if not entity:
        return _back("/entities", err=_flash(request, "flash.error.no_such_entity"))
    if entity["archived_at"]:
        return _back("/entities", err=_flash(request, "flash.error.already_archived"))
    used = db.query_one(
        "SELECT COUNT(*) AS n FROM apartment WHERE "
        f"(legal_entity_id = ? OR data_controller_entity_id = ?) AND {db.null_safe_eq('owner_user_id')}",
        (entity_id, entity_id, access.owner_id(request)),
    )
    if used and used["n"]:
        return _back(
            "/entities",
            err=_flash(request, "flash.error.entity_has_properties"),
        )
    db.update("legal_entity", entity_id, {"archived_at": db.utcnow()})
    db.audit("entity_archived", f"id={entity_id}")
    return _back("/entities", msg=_flash(request, "flash.entities.archived", name=entity["name"]))


@router.post("/entities/{entity_id}/unarchive")
async def unarchive_entity(entity_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, f"/entities?edit={entity_id}")
    entity = access.entity(request, entity_id)
    if not entity:
        return _back("/entities", err=_flash(request, "flash.error.no_such_entity"))
    if not entity["archived_at"]:
        return _back(return_to, err=_flash(request, "flash.error.not_archived"))
    db.update("legal_entity", entity_id, {"archived_at": None})
    db.audit("entity_unarchived", f"id={entity_id}")
    return _back(return_to, msg=_flash(request, "flash.entities.restored", name=entity["name"]))


@router.post("/entities/{entity_id}/delete")
def delete_entity(entity_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    entity = access.entity(request, entity_id)
    if not entity:
        return _back("/entities", err=_flash(request, "flash.error.no_such_entity"))
    if not entity["archived_at"]:
        return _back("/entities", err=_flash(request, "flash.error.archive_entity_first"))
    used = db.query_one(
        "SELECT COUNT(*) AS n FROM apartment WHERE "
        f"(legal_entity_id = ? OR data_controller_entity_id = ?) AND {db.null_safe_eq('owner_user_id')}",
        (entity_id, entity_id, access.owner_id(request)),
    )
    if used and used["n"]:
        return _back("/entities", err=_flash(request, "flash.error.detach_properties_first"))
    invoiced = db.query_one(
        "SELECT COUNT(*) AS n FROM invoice WHERE legal_entity_id = ?", (entity_id,)
    )
    if invoiced and invoiced["n"]:
        return _back("/entities", err=_flash(request, "flash.error.entity_has_invoices"))
    db.execute("DELETE FROM legal_entity WHERE id = ?", (entity_id,))
    db.audit("entity_deleted", f"id={entity_id}")
    return _back("/entities", msg=_flash(request, "flash.entities.deleted"))


# --- apartments ----------------------------------------------------------

# 0884: must stay above /apartments/{apartment_id}, which would otherwise match it.
@router.get("/apartments/ruian-suggest")
def apartments_ruian_suggest(request: Request, q: str = ""):
    owner = access.owner_id(request)
    if owner is None:
        return JSONResponse([], status_code=401)
    if not ruian_lookup.enabled() or ruian_lookup.usable_query(q) is None or ruian_lookup.rate_limited(owner):
        return JSONResponse([])
    ruian_lookup.record_lookup(owner)
    return JSONResponse(ruian_lookup.suggest(q))


@router.get("/apartments")
def apartments_list(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    rows = db.query(
        "SELECT a.*, e.name AS entity_name, "
        "  (SELECT COUNT(*) FROM ical_feed f WHERE f.apartment_id = a.id AND f.active = 1) AS feeds, "
        "  (SELECT COUNT(*) FROM ical_feed f WHERE f.apartment_id = a.id AND f.active = 1 AND f.last_status = 'error') AS feed_errors, "
        "  (SELECT COUNT(*) FROM reservation r WHERE r.apartment_id = a.id AND r.status = 'active' AND r.source = 'manual') AS manual_stays, "
        "  (SELECT COUNT(*) FROM reservation r WHERE r.apartment_id = a.id AND r.status = 'active') AS reservations "
        "FROM apartment a LEFT JOIN legal_entity e ON e.id = a.legal_entity_id "
        f"WHERE a.archived_at IS NULL AND {db.null_safe_eq('a.owner_user_id')} ORDER BY a.internal_name",
        (access.owner_id(request),),
    )
    archived = db.query(
        "SELECT a.*, e.name AS entity_name, "
        "  (SELECT COUNT(*) FROM ical_feed f WHERE f.apartment_id = a.id AND f.active = 1) AS feeds, "
        "  (SELECT COUNT(*) FROM reservation r WHERE r.apartment_id = a.id AND r.status = 'active') AS reservations "
        "FROM apartment a LEFT JOIN legal_entity e ON e.id = a.legal_entity_id "
        f"WHERE a.archived_at IS NOT NULL AND {db.null_safe_eq('a.owner_user_id')} ORDER BY a.archived_at DESC",
        (access.owner_id(request),),
    )
    # 0078: the read-only guest-link summary shows the link the host copies,
    # read without creating a slug (guest_slug.current, never ensure, on GET).
    enriched = [
        {
            "apartment": row,
            "issues": validation.errors_only(_apartment_issues(row)),
            "link_key": guest_slug.current(int(row["id"])) or (row["permalink_token"] or ""),
        }
        for row in rows
    ]
    # 0098: the full URL the host copies (as Settings → Guest links shows it).
    for item in enriched:
        item["link_url"] = (
            f"{config.PUBLIC_BASE_URL}/l/{item['link_key']}" if item["link_key"] else ""
        )
    # 0530: four setup chips per property (police, calendar, lock, stay fee).
    auth_failed = {
        int(alert["apartment_id"])
        for alert in db.query(
            "SELECT apartment_id FROM alert WHERE owner_user_id = ? "
            "AND kind = 'ubyport_auth_failed' AND resolved_at IS NULL",
            (access.owner_id(request),),
        )
        if alert["apartment_id"] is not None
    }
    for item in enriched:
        apartment = item["apartment"]
        apartment_id = int(apartment["id"])
        base = f"/apartments/{apartment_id}"
        has_feeds = int(apartment["feeds"] or 0) > 0
        feed_error = int(apartment["feed_errors"] or 0) > 0
        has_manual_stays = int(apartment["manual_stays"] or 0) > 0
        police_bad = bool(item["issues"]) or apartment_id in auth_failed
        lock_ok = bool(apartment["lock_id"])
        item["chips"] = [
            {
                "key": "police",
                "state": "bad" if police_bad else "ok",
                "href": f"{base}?view=settings&section=reporting#ubyport",
            },
            {
                "key": "calendar",
                "state": (
                    "ok"
                    if has_feeds and not feed_error
                    else "off" if not has_feeds and has_manual_stays else "bad"
                ),
                "href": f"{base}?view=bookings#calendars",
            },
            {
                "key": "lock",
                "state": "ok" if lock_ok else "off",
                "href": (
                    f"{base}?view=settings&section=lock#door-code"
                    if lock_ok
                    else f"{base}?view=settings&section=property#basics"
                ),
            },
            {
                "key": "fee",
                "state": "ok" if stay_fee.is_active(apartment) else "off",
                "href": f"{base}?view=settings&section=reporting#stay-fee-settings",
            },
        ]
    archived_rows = [
        {"apartment": row, "issues": validation.errors_only(_apartment_issues(row))} for row in archived
    ]
    entities = access.entities(request)
    owner_id = access.owner_id(request)
    return render(
        request,
        "apartments.html",
        {
            "rows": enriched,
            "archived_rows": archived_rows,
            # With no operator there is nothing the property form can attach to,
            # so the empty state names the operator as the first step instead.
            "has_operator": bool(entities),
            # 0078: shared records reached once from Properties, in their own scope.
            "business_href": (
                entity_editor_url(entities[0]["id"], "/apartments") if len(entities) == 1
                else "/entities"
            ) if entities else "",
            "lock_account": bool(ttlock.enabled() and ttlock.account_for(owner_id)),
            "last_sync": db.get_setting("last_ical_sync"),
        },
    )


@router.get("/apartments/new")
def apartment_new(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    selected_entity_id = _query_int(request, "legal_entity_id")
    entities = access.entities(request)
    if selected_entity_id and not any(entity["id"] == selected_entity_id for entity in entities):
        selected_entity_id = None
    not_found, copy_ctx = _property_copy_form_context(request)
    if not_found:
        return not_found
    prefill = copy_ctx["property_prefill"]
    if not selected_entity_id and prefill.get("legal_entity_id"):
        selected_entity_id = prefill["legal_entity_id"]
    return _render_apartment_new(request, entities, selected_entity_id, copy_ctx)


def _render_apartment_new(
    request: Request,
    entities: List[Dict[str, Any]],
    selected_entity_id: Optional[int],
    copy_ctx: Dict[str, Any],
    *,
    draft: Optional[Dict[str, Any]] = None,
    operator_error: Optional[str] = None,
    extra: Optional[Dict[str, Any]] = None,
    status_code: int = 200,
):
    prefill = copy_ctx["property_prefill"]
    account = payments.czech_account_parts(prefill.get("stay_fee_council_account") or "")
    return render(
        request,
        "apartment_form.html",
        {
            "rate_from_default": stay_fee_routes.rate_from_default(),
            "apartment": None,
            "entities": entities,
            "selected_entity_id": selected_entity_id,
            "purposes": codelists.purpose_options("en"),
            "account": account,
            "more_options_open": _more_options_open(request, []),
            **copy_ctx,
            "draft": draft or {},
            "operator_error": operator_error,
            **(extra or {}),
        },
        status_code=status_code,
    )


def _refuse_apartment_create(
    request: Request,
    form,
    operator_error: Optional[str],
    *,
    name_error: bool = False,
    address_errors: Optional[Dict[str, str]] = None,
):
    """Render the new-property form again with what the host typed.

    0092: settings copied from another property travel as hidden fields; a
    refusal keeps them (and names their source) so a retry still copies them.
    """
    draft = _property_draft(form)
    prefill: Dict[str, Any] = {}
    for key in _COPY_PROPERTY_KEYS:
        if key in ("legal_entity_id", "data_controller_entity_id"):
            continue
        if key in form:
            prefill[key] = _form_str(form, key)
    if draft["data_controller_entity_id"]:
        prefill["data_controller_entity_id"] = draft["data_controller_entity_id"]
    copy_from_id = _form_int(form, "copy_from")
    source = access.apartment(request, copy_from_id) if copy_from_id else None
    copy_ctx = {
        "copy_property_peers": access.apartments(request),
        "copy_from_id": source["id"] if source else None,
        "property_prefill": prefill,
        "copied_from_name": source["internal_name"] if source else None,
        "apartment": None,
    }
    refused = bool(operator_error or name_error or address_errors)
    return _render_apartment_new(
        request,
        access.entities(request),
        draft["legal_entity_id"],
        copy_ctx,
        draft=draft,
        operator_error=operator_error,
        extra={"name_error": name_error, "address_errors": address_errors or {}},
        status_code=400 if refused else 200,
    )


def _create_address_errors(payload: Dict[str, Any]) -> Dict[str, str]:
    """The police address is required: at create and on every Settings save
    (owner, 2026-10-13). Municipality, house number, postcode and street must be
    present and every typed component must pass the per-field check before
    anything is written. Saved exactly as typed."""
    errors: Dict[str, str] = {}
    for issue in validation.errors_only(validation.validate_apartment(dict(payload))):
        if issue.field in _ADDRESS_ONLY_FIELDS:
            errors.setdefault(issue.field, issue.message)
    # Owner decision 2026-11-08: the street is mandatory on the forms. Deliberately NOT in
    # validation.validate_apartment, which is the UbyPort submit gate: existing apartments
    # without a street must keep filing (reporting.py sends uStr as optional).
    if not (payload.get("addr_street") or "").strip():
        errors.setdefault("addr_street", "Street is required.")
    return errors


APARTMENT_TEXT_FIELDS = (
    "internal_name",
    "city_en",
    "addr_okres",
    "addr_obec",
    "addr_obec_cast",
    "addr_street",
    "addr_house_no",
    "addr_orient_no",
    "addr_zip",
    "uby_idub",
    "uby_mark",
    "uby_name",
    "uby_contact",
    "uby_ws_user",
    "guest_message",
    "notes",
)

_COPY_PROPERTY_KEYS = (
    "legal_entity_id",
    "data_controller_entity_id",
    "automation_mode",
    "submit_after_hours",
    "default_purpose",
    "permalink_window_days",
    "permalink_reachback_days",
    "stay_fee_rate_czk",
    "stay_fee_cadence",
    "stay_fee_authority_name",
    "stay_fee_authority_address",
    "stay_fee_authority_contact",
    "stay_fee_payee",
    "stay_fee_instruction",
    "stay_fee_council_account",
)


def _property_copy_value_empty(key: str, value: Any) -> bool:
    if value is None:
        return True
    if key in {
        "legal_entity_id",
        "data_controller_entity_id",
        "submit_after_hours",
        "permalink_window_days",
        "permalink_reachback_days",
        "stay_fee_rate_czk",
    }:
        return not value
    if isinstance(value, str):
        return not value.strip()
    return False


def _property_copy_values(source: Dict[str, Any]) -> Dict[str, Any]:
    copied: Dict[str, Any] = {}
    for key in _COPY_PROPERTY_KEYS:
        value = source[key]
        if _property_copy_value_empty(key, value):
            continue
        copied[key] = value
    return copied


def _apply_property_copy(
    apartment: Dict[str, Any], copy_values: Dict[str, Any]
) -> Dict[str, Any]:
    merged = dict(apartment)
    for key, value in copy_values.items():
        if not _property_copy_value_empty(key, merged.get(key)):
            continue
        merged[key] = value
    return merged


def _property_copy_form_context(
    request: Request,
    *,
    apartment: Optional[Dict[str, Any]] = None,
    apartment_id: Optional[int] = None,
) -> tuple[Optional[Response], Dict[str, Any]]:
    """Load copy_from prefill, or return a 404 when the source is out of scope."""
    peers = [
        row
        for row in access.apartments(request)
        if apartment_id is None or row["id"] != apartment_id
    ]
    # 0424: copying is a first-time step. Settings offers it only until setup is finished.
    if apartment_id is not None:
        setup = property_setup.load(apartment_id)
        if not setup or setup["finished"]:
            peers = []
    copy_from_id = _query_int(request, "copy_from")
    property_prefill: Dict[str, Any] = {}
    copied_from_name: Optional[str] = None
    display_apartment = apartment
    if copy_from_id and (apartment_id is None or copy_from_id != apartment_id):
        source = access.apartment(request, copy_from_id)
        if not source:
            return Response("Not found.", status_code=404), {}
        copy_values = _property_copy_values(source)
        copied_from_name = source["internal_name"]
        if display_apartment is None:
            property_prefill = copy_values
        else:
            display_apartment = _apply_property_copy(display_apartment, copy_values)
    return None, {
        "copy_property_peers": peers,
        "copy_from_id": copy_from_id,
        "property_prefill": property_prefill,
        "copied_from_name": copied_from_name,
        "apartment": display_apartment,
    }


def _wizard_setup_step(form) -> str:
    step = _form_str(form, "setup_step")
    return step if step in property_setup.STEPS else ""


def _wizard_step_payload(form, step: str) -> Dict[str, Any]:
    """Only the columns this wizard step owns."""
    from . import stay_fees as stay_fee_routes

    payload: Dict[str, Any] = {}
    if step == "property":
        for field in property_setup.STEP_FIELDS["property"]:
            if field in APARTMENT_TEXT_FIELDS:
                payload[field] = _form_str(form, field)
        if "addr_zip" in payload:
            payload["addr_zip"] = validation.normalise_zip(payload.get("addr_zip", ""))
        payload["city_en"] = property_setup.guest_city(payload.get("addr_obec", ""))
        payload["legal_entity_id"] = _form_int(form, "legal_entity_id")
        payload["data_controller_entity_id"] = _form_int(form, "data_controller_entity_id")
        purpose = _form_str(form, "default_purpose", validation.DEFAULT_PURPOSE)
        payload["default_purpose"] = purpose if purpose in validation.PURPOSE_CODES else "10"
    elif step == "police":
        for field in property_setup.STEP_FIELDS["police"]:
            payload[field] = _form_str(form, field)
        payload["uby_mark"] = payload["uby_mark"].upper()
        if "automation_mode" in form:
            # 0884: the automation choice cards live on the police step.
            payload.update(_automation_timing_values(form))
    elif step == "stay_fee":
        payload.update(stay_fee_routes.fee_form_values(form))
    elif step == "door_lock":
        pass
    elif step == "automation":
        payload.update(_automation_timing_values(form))
    return payload


def _automation_timing_values(form) -> Dict[str, Any]:
    """The one normaliser for "When to send to UbyPort" (mode + delay hours).

    0098: shared by the Settings → Automation save (via _apartment_payload) and
    the inline timing control on Properties, so both store identical values.
    """
    # A brand-new property starts on Manual: a first-time host should see one
    # send themselves before anything leaves for the police.
    mode = _form_str(form, "automation_mode", "manual")
    return {
        "automation_mode": mode if mode in reporting.AUTOMATION_MODES else "manual",
        "submit_after_hours": min(_form_int(form, "submit_after_hours") or 24, 48),
    }


def automation_choice_error(form) -> Optional[str]:
    """0884: the timing save's own checks, for the police step's cards. A flash key or None."""
    mode = _form_str(form, "automation_mode")
    if mode not in reporting.AUTOMATION_MODES:
        return "flash.properties.timing_invalid"
    if mode == "scheduled":
        hours = _form_int(form, "submit_after_hours")
        if hours is None or not 1 <= hours <= 48:
            return "flash.properties.timing_hours"
    return None


def _apartment_payload(form) -> Dict[str, Any]:
    payload: Dict[str, Any] = {field: _form_str(form, field) for field in APARTMENT_TEXT_FIELDS}
    payload["guest_message"] = payload["guest_message"][:1000]
    payload["uby_mark"] = payload["uby_mark"].upper()
    payload["addr_zip"] = validation.normalise_zip(payload["addr_zip"])
    payload["city_en"] = property_setup.guest_city(payload["addr_obec"])
    payload["legal_entity_id"] = _form_int(form, "legal_entity_id")
    payload["data_controller_entity_id"] = _form_int(
        form, "data_controller_entity_id"
    )
    payload.update(_automation_timing_values(form))
    payload["permalink_window_days"] = _form_int(form, "permalink_window_days") or 1  # 0211: default 1 day
    payload["permalink_reachback_days"] = validation.normalise_reachback_days(
        _form_int(form, "permalink_reachback_days")
    )
    policy = _form_str(form, "passport_photo_policy", "off")
    payload["passport_photo_policy"] = (
        policy if policy in ("off", "required_foreign") else "off"
    )
    payload["ocr_scan"] = 1 if _form_str(form, "ocr_scan", "") == "1" else 0
    if "stay_fee_rate_czk" in form:
        # 0077: the one fee normaliser (routes/stay_fees.py).
        payload.update(stay_fee_routes.fee_form_values(form))
    purpose = _form_str(form, "default_purpose", validation.DEFAULT_PURPOSE)
    payload["default_purpose"] = purpose if purpose in validation.PURPOSE_CODES else "10"
    # 0088: no activity switch. A submitted "active" value means nothing; only
    # archiving stops a property (_save_apartment_form keeps archived ones off).
    payload["active"] = 1
    return payload


def _apply_police_defaults(payload: Dict[str, Any], entities: List[Dict[str, Any]]) -> None:
    """Fill empty police header fields from data the host already entered.

    Only the abbreviation (from the web-service login) and the contact (from
    the operator e-mail) are derived. The facility name is never guessed: it
    must match the "Ubytovací zařízení" line of the police letter, and a
    property or listing name gets reports rejected (0097).
    """
    if not (payload.get("uby_mark") or "").strip():
        mark = validation.mark_from_ws_user(payload.get("uby_ws_user") or "")
        if mark:
            payload["uby_mark"] = mark
    if not (payload.get("uby_contact") or "").strip():
        entity_id = payload.get("legal_entity_id")
        if entity_id:
            entity = next((row for row in entities if row["id"] == entity_id), None)
            if entity:
                email = (entity.get("contact_email") or "").strip()
                if email:
                    payload["uby_contact"] = email[:50]


@router.post("/apartments")
async def apartment_create(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    payload = _apartment_payload(form)
    if "operator_refresh" in form:
        # "Check again" after adding business details in another tab: show the
        # same draft with the new operator list; nothing is written.
        return _refuse_apartment_create(request, form, None)
    # 0092: name, operator and a typed address are all checked before any
    # write; a refusal keeps every typed value on the page.
    name_error = not payload["internal_name"].strip()
    operator_error = _property_operator_error(request, form, payload)
    address_errors = _create_address_errors(payload)
    if name_error or operator_error or address_errors:
        return _refuse_apartment_create(
            request,
            form,
            operator_error,
            name_error=name_error,
            address_errors=address_errors,
        )
    _apply_police_defaults(payload, access.entities(request))
    payload.pop("_stay_fee_account_raw", None)
    payload.pop(stay_fee_routes.GUEST_OPERATOR_ACCOUNT_RAW, None)
    # 0897: an invalid Revolut link is cleared on create (the create form does not show the block).
    guest_link = payload.pop(stay_fee_routes.GUEST_LINK_RAW, None)
    if guest_link and not stay_fee_routes.revolut_link_ok(guest_link):
        payload["stay_fee_guest_revolut_link"] = None
    if not payload["guest_message"].strip():
        payload["guest_message"] = _host_text(request, "apartment.form.guest_message.default")
    payload["permalink_token"] = auth.new_permalink_token()
    payload["permalink_pin"] = auth.new_permalink_pin()
    payload["created_at"] = db.utcnow()
    payload["owner_user_id"] = access.owner_id(request)
    payload["active"] = 1
    if payload["data_controller_entity_id"] == payload["legal_entity_id"]:
        payload["data_controller_entity_id"] = None
    password = _form_str(form, "uby_ws_password")
    payload["uby_ws_password_enc"] = db.encrypt_secret(password) if password else None
    apartment_id = db.insert("apartment", payload)
    if "stay_fee_rate_czk" in payload:
        # 1028: the first rate applies from the beginning (dated history row).
        stay_fee_routes.record_rate_change(apartment_id, payload["stay_fee_rate_czk"], form, previous=0)
    guest_slug.ensure(db.query_one("SELECT * FROM apartment WHERE id = ?", (apartment_id,)))
    db.audit("apartment_created", f"id={apartment_id}")
    # 0096: a new property starts its guided setup at the calendar.
    property_setup.start(apartment_id)
    return _back(
        f"/apartments/{apartment_id}/setup/calendar",
        msg=_flash(request, "flash.apartments.created"),
    )


@router.get("/apartments/{apartment_id}")
def apartment_detail(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    apartment = _ensure_apartment_pin(
        access.apartment(request, apartment_id)
    )
    if not apartment:
        raise HTTPException(status_code=404)
    not_found, copy_ctx = _property_copy_form_context(
        request, apartment=apartment, apartment_id=apartment_id
    )
    if not_found:
        return not_found
    return _render_apartment_detail(request, copy_ctx["apartment"], copy_ctx)


# 0094: GET-only presentation choice of the property page; never a data endpoint.
PROPERTY_VIEWS = ("overview", "bookings", "settings")
# 0096: Door lock is its own group, between Reporting & fees and Automation.
PROPERTY_SETTINGS_SECTIONS = ("property", "guests", "reporting", "lock", "automation")


def _property_view_state(
    request: Request,
    extra: Optional[Dict[str, Any]],
    *,
    lock_available: bool = True,
) -> Dict[str, Any]:
    extra = extra or {}
    view = extra.get("property_view") or request.query_params.get("view") or ""
    section = extra.get("settings_section") or request.query_params.get("section") or ""
    if section not in PROPERTY_SETTINGS_SECTIONS:
        # 0984: keep ?section=lock when TTLock is off-plan; lock section still renders #lock-unavailable.
        section = ""
    if view not in PROPERTY_VIEWS:
        view = "settings" if section else "overview"
    return {
        "property_view": view,
        "settings_section": section or "property",
        "add_calendar": request.query_params.get("add_calendar") == "1",
    }


def _setup_facts(apartment_id: int) -> Dict[str, Any]:
    """0100: what the record already says about the setup steps.

    Stays and registered guests count only outside the guide's own demo stay.
    """
    stays = db.query_one(
        "SELECT COUNT(*) AS n FROM reservation r WHERE r.apartment_id = ? "
        f"AND r.archived_at IS NULL AND {demo.NOT_DEMO_STAY_SQL}",
        (apartment_id,),
    )["n"]
    registered = db.query_one(
        "SELECT 1 AS n FROM guest g JOIN reservation r ON r.id = g.reservation_id "
        "WHERE r.apartment_id = ? AND g.entered_by = 'guest' "
        f"AND {demo.NOT_DEMO_STAY_SQL} LIMIT 1",
        (apartment_id,),
    )
    return {"stays": int(stays or 0), "guests_registered": bool(registered)}


def _setup_state(apartment, *, feeds: int, report_complete: bool, stays: int) -> Optional[Dict[str, Any]]:
    """0100: the stored guide, or the guide of a property made before it.

    A property with no stored guide gets one unless it is already set up:
    police details complete and stays on the way. Archived, switched-off and
    built-in demo properties get none.
    """
    state = property_setup.load(apartment["id"])
    set_up = report_complete and (feeds or stays)
    if state:
        if state["legacy"] and set_up and not state["finished"]:
            # The same bar as an unstored one: Fee and Door lock are optional.
            property_setup.finish(apartment["id"])
            return property_setup.load(apartment["id"])
        return state
    if apartment["archived_at"] or not apartment["active"] or demo.is_demo_apartment(apartment):
        return None
    if set_up:
        return None
    return property_setup.legacy_state()


def _setup_guide_bundle(
    apartment,
    *,
    feeds: Optional[List[Any]] = None,
    lock_available: Optional[bool] = None,
) -> Dict[str, Any]:
    """Feeds, facts, stored state and the current guide — one load per request."""
    apt_id = apartment["id"]
    if feeds is None:
        feeds = db.query("SELECT id FROM ical_feed WHERE apartment_id = ?", (apt_id,))
    feed_count = len(feeds)
    issues = _apartment_issues(apartment)
    report_complete = all(
        item["done"]
        for item in _readiness(apartment, [], issues, bool(feeds), invite=False)["report"]
    )
    facts_row = _setup_facts(apt_id)
    facts_payload = {
        "feeds": feed_count,
        "stays": facts_row["stays"],
        "guests_registered": facts_row["guests_registered"],
        "report_complete": report_complete,
    }
    state = _setup_state(
        apartment, feeds=feed_count, report_complete=report_complete, stays=facts_row["stays"]
    )
    if lock_available is None:
        lock_available = ttlock.allowed_for(apartment["owner_user_id"])
    guide = None
    if state and not state.get("finished"):
        guide = property_setup.current(
            apartment,
            state,
            feeds=feed_count,
            report_complete=report_complete,
            lock_available=lock_available,
            stays=facts_row["stays"],
            guests_registered=facts_row["guests_registered"],
        )
    return {
        "feeds": feeds,
        "feed_count": feed_count,
        "facts_payload": facts_payload,
        "facts_row": facts_row,
        "state": state,
        "guide": guide,
        "report_complete": report_complete,
        "lock_available": lock_available,
    }


def _setup_progress(
    apartment, feeds, readiness, lock_available: bool, *, bundle: Optional[Dict[str, Any]] = None
) -> Optional[Dict[str, Any]]:
    """0102: compact setup progress for the property Overview card."""
    if bundle is None:
        bundle = _setup_guide_bundle(
            apartment, feeds=feeds, lock_available=lock_available
        )
    state = bundle["state"]
    facts_payload = bundle["facts_payload"]
    if not state or state["finished"]:
        return None
    if state.get("hidden"):
        return {
            "hidden": True,
            "done": property_setup.done_count(
                state, apartment, facts_payload, lock_available=lock_available
            ),
            "total": property_setup.TOTAL_STEPS,
            "continue_url": property_setup.wizard_url(apartment["id"], "calendar"),
        }
    guide = bundle["guide"]
    if (
        guide is None
        and not state["finished"]
        and property_setup.load(apartment["id"])
        and (state.get("legacy") or state.get("tested"))
    ):
        property_setup.finish(apartment["id"])
        return None
    if not guide:
        return None
    return {
        "done": guide["done_count"],
        "total": guide["total"],
        "continue_url": guide["url"],
        "reporting_waiting": guide.get("reporting_waiting"),
        "hidden": False,
    }


def _door_code_context(apartment, apartment_id: int) -> Optional[Dict[str, Any]]:
    """Lock editor context for the property page and the setup wizard. One copy."""
    if not ttlock.allowed_for(apartment["owner_user_id"]):
        return None
    account = ttlock.account_for(apartment["owner_user_id"])
    locks = [
        {
            **lock,
            "used_by": ", ".join(
                _properties_using_lock(
                    apartment["owner_user_id"], lock["lock_id"], apartment_id
                )
            ),
        }
        for lock in (ttlock.locks_of(account) if account else [])
    ]
    free_locks = [lock for lock in locks if not lock["used_by"]]
    selected = next((lock for lock in locks if lock["lock_id"] == apartment["lock_id"]), None)
    cin, cout = apartment["checkin_hour"], apartment["checkout_hour"]
    enabled = apartment["lock_provider"] == "ttlock"
    # 0954: the one state every surface reads (strip card, health row, lock section).
    online = bool(account and account["status"] == "ok" and selected)
    if not enabled:
        state = "off"
    elif cin is None or cout is None:
        state = "times"
    elif not online:
        state = "offline"
    else:
        state = "on"
    return {
        "account": account,
        "locks": locks,
        "enabled": enabled,
        "state": state,
        "first_lock": bool(
            apartment["lock_provider"] != "ttlock" and not apartment["lock_id"] and len(free_locks) == 1
        ),
        "lock_id": apartment["lock_id"],
        "default_lock_id": free_locks[0]["lock_id"] if len(free_locks) == 1 else "",
        # 0400: 0 means every connected lock serves another property.
        "free_lock_count": len(free_locks),
        "checkin_hour": cin,
        "checkout_hour": cout,
        "tz_warning": bool(selected and _lock_tz_wrong(selected["tz_offset_ms"])),
        "overlap": _door_code_hours_overlap(cin, cout),
        "buffer": config.DOOR_CODE_BUFFER_HOURS,
        "test_mode": not getattr(config, "DOOR_CODES_LIVE", False),
    }


def _fee_signature_context(request: Request, apartment) -> Optional[Dict[str, Any]]:
    """0209: the operator's stay-fee report signature, shown with the stay fee."""
    entity_id = dict(apartment).get("legal_entity_id")
    entity = access.entity(request, int(entity_id)) if entity_id else None
    if not entity:
        return None
    preview = db.decrypt_field(entity["signature_png_enc"]) if entity["signature_png_enc"] else ""
    return {"entity": entity, "preview": preview or ""}


def _render_apartment_detail(
    request: Request,
    apartment: Dict[str, Any],
    copy_ctx: Dict[str, Any],
    *,
    operator_error: Optional[str] = None,
    extra: Optional[Dict[str, Any]] = None,
    status_code: int = 200,
):
    apartment_id = apartment["id"]
    feeds = [
        _feed_display(dict(feed), request)
        for feed in db.query("SELECT * FROM ical_feed WHERE apartment_id = ? ORDER BY id", (apartment_id,))
    ]
    entities = access.entities(request)
    issues = list(_apartment_issues(apartment))
    # A connected calendar or a hand-typed stay both mean guests are on their
    # way, which is all the "Ready to invite guests" list asks about.
    link_key = guest_slug.link_key(apartment)
    has_stays = any(feed["active"] for feed in feeds) or bool(
        db.query_one(
            "SELECT 1 AS present FROM reservation WHERE apartment_id = ? "
            "AND COALESCE(source, '') != 'demo' LIMIT 1",
            (apartment_id,),
        )
    )
    door_code = _door_code_context(apartment, apartment_id)
    readiness = _readiness(apartment, entities, issues, has_stays)
    setup_bundle = _setup_guide_bundle(apartment, feeds=feeds, lock_available=door_code is not None)
    # 1099: the short editor. First setup opens one section at a time; the
    # setup completes only after a passing connection test (``tested``).
    setup_state = setup_bundle["state"]
    setup_facts = {**setup_bundle["facts_payload"], "door_code": door_code["state"] if door_code else ""}
    ready_card = False
    if property_setup.is_first_setup(setup_state) and property_setup.setup_complete(
        apartment, setup_facts, setup_state
    ):
        property_setup.finish(apartment_id)
        ready_card = property_setup.celebrate_once(apartment_id)
        setup_bundle = _setup_guide_bundle(apartment, feeds=feeds, lock_available=door_code is not None)
        setup_state = setup_bundle["state"]
    first_setup = property_setup.is_first_setup(setup_state) and not ready_card
    setup_open_key = property_setup.open_section(apartment, setup_facts, setup_state) if first_setup else None
    query = request.query_params
    section_explicit = (
        "section" in query and not ready_card and not (first_setup and query.get("saved") == "1")
    )
    short_editor = {
        "first_setup": first_setup,
        "setup_open": f"sec-{setup_open_key}" if setup_open_key else "",
        "section_explicit": section_explicit,
        "section_minutes": property_setup.SECTION_MINUTES,
        "section_done": {
            key: property_setup.section_done(key, apartment, setup_facts, setup_state)
            for key in property_setup.SECTION_MINUTES
        },
        "police_reported": bool(setup_facts.get("report_complete")),
        "ready_card": ready_card,
        "ready_qr": payments.qr_data_uri(f"{config.PUBLIC_BASE_URL}/l/{link_key}") if ready_card else "",
    }
    setup_progress = _setup_progress(
        apartment, feeds, readiness, door_code is not None, bundle=setup_bundle
    )
    setup_stored = property_setup.load(apartment_id)
    return render(
        request,
        "apartment_form.html",
        {
            "rate_from_default": stay_fee_routes.rate_from_default(),
            "apartment": apartment,
            "fee_signature": _fee_signature_context(request, apartment),
            "door_code": door_code,
            "leon_card": _leon_card_state(apartment),  # 0396
            "lock_panel": (
                {**_smart_lock_panel_context(request), "return_to": f"/apartments/{apartment_id}?view=settings&section=lock"}
                if door_code is not None
                else None
            ),
            "entities": entities,
            "feeds": feeds,
            "issues": issues,
            "readiness": readiness,
            # 0244: the live health check on the property overview.
            "health": property_health.checks(apartment, feeds, readiness, door_code),
            "more_options_open": _more_options_open(request, issues, readiness),
            "purposes": codelists.purpose_options("en"),
            "permalink": f"{config.PUBLIC_BASE_URL}/l/{link_key}",
            "link_key": link_key,
            "link_base": f"{config.PUBLIC_BASE_URL}/l/",
            "pin": apartment["permalink_pin"] or "",
            "has_password": bool(apartment["uby_ws_password_enc"]),
            "codelist_fetched": codelists.last_fetched(codelists.KIND_COUNTRIES),
            "account": payments.czech_account_parts(apartment["stay_fee_council_account"] or ""),
            "back_href": _property_back_href(request, apartment["id"]),
            "fee_return_to": stay_fee_routes.fee_return_path(
                request.query_params.get("return_to"), apartment["id"]
            ),
            "fee_template_peers": [
                peer
                for peer in access.apartments(request)
                if peer["id"] != apartment["id"]
                and int(peer["stay_fee_rate_czk"] or 0) > 0
            ],
            "guest_pay_operator": stay_fee_routes.guest_pay_operator_context(
                apartment,
                next(
                    (row for row in entities if row["id"] == apartment["legal_entity_id"]),
                    None,
                ),
            ),
            **copy_ctx,
            "apartment": apartment,
            "operator_error": operator_error,
            "calendar_platforms": CALENDAR_PLATFORMS,
            "just_created": request.query_params.get("created") == "1",
            "setup_progress": setup_progress,
            "setup_checklist": property_setup.checklist(
                setup_bundle["state"] or property_setup.legacy_state(), apartment,
                setup_bundle["facts_payload"], lock_available=door_code is not None,
            ),
            "setup_finished": bool(setup_stored and setup_stored.get("finished")),
            "setup_hidden": bool(setup_progress and setup_progress.get("hidden")),
            "police_findings": police_check.findings_for(
                host_i18n.lang_from_request(request), apartment
            ),
            **short_editor,
            **(extra or {}),
            **_property_view_state(request, extra, lock_available=door_code is not None),
        },
        status_code=status_code,
    )


def _render_property_detail(
    apartment_id: int,
    request: Request,
    *,
    extra: Optional[Dict[str, Any]] = None,
    status_code: int = 200,
):
    """The property page with extra context (0089: a refused calendar draft)."""
    apartment = _ensure_apartment_pin(access.apartment(request, apartment_id))
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    copy_ctx = {
        "copy_property_peers": [
            row for row in access.apartments(request) if row["id"] != apartment_id
        ],
        "copy_from_id": None,
        "property_prefill": {},
        "copied_from_name": None,
    }
    return _render_apartment_detail(
        request, apartment, copy_ctx, extra=extra, status_code=status_code
    )


def _save_error(section: str, target: str) -> Dict[str, str]:
    """1024: one failed field: the accordion that holds it and the input to focus."""
    return {"section": section, "target": target}


def _letter_saved_now(apartment, name: str, value: str) -> str:
    saved = (apartment[name] or "").strip()
    return saved if saved and saved != value else ""


_LETTER_BOX_LABELS = (
    ("uby_idub", "setup.label.idub"),
    ("uby_ws_user", "setup.label.login"),
    ("uby_ws_password", "setup.label.password"),
    ("uby_mark", "setup.label.mark"),
    ("uby_name", "setup.label.facility"),
)


def _letter_fill(result) -> Dict[str, Dict[str, str]]:
    """1100: the five boxes from a parsed letter: {name: {"state", "value"}}.

    Values only for filled states. The password value lives only in this
    request's answer to the host's own paste; it is never logged or stored.
    """
    items = dict(result.fields)
    items["uby_ws_password"] = result.password
    items["uby_name"] = result.facility
    out: Dict[str, Dict[str, str]] = {}
    for name, _key in _LETTER_BOX_LABELS:
        item = items.get(name)
        state = item.state if item else "missing"
        filled = bool(item and state in police_letter.FILLED_STATES and item.value)
        out[name] = {"state": state, "value": item.value if filled else ""}
    return out


def _letter_message(lang: str, filled: List[str], missing: List[str]) -> str:
    """1100: one status line: what was filled and what to type."""
    labels = dict(_LETTER_BOX_LABELS)
    parts = []
    if filled:
        names = ", ".join(host_i18n.translate(lang, labels[name]) for name in filled)
        parts.append(host_i18n.translate(lang, "police_letter.filled", names=names))
    if missing:
        names = ", ".join(host_i18n.translate(lang, labels[name]) for name in missing)
        parts.append(host_i18n.translate(lang, "police_letter.type_rest", names=names))
    return " ".join(parts)


def _refuse_apartment_save(
    request: Request,
    apartment: Dict[str, Any],
    form,
    operator_error: Optional[str],
    address_errors: Optional[Dict[str, str]] = None,
    shared_time_error: Optional[str] = None,
    lock_times_error: bool = False,
):
    """Render the property page again with the host's unsaved values."""
    draft = dict(apartment)
    submitted = _property_draft(form)
    for field in APARTMENT_TEXT_FIELDS:
        if field in form:
            draft[field] = submitted[field]
    draft["legal_entity_id"] = submitted["legal_entity_id"]
    if "data_controller_entity_id" in form:
        draft["data_controller_entity_id"] = submitted["data_controller_entity_id"]
    for field in ("checkin_hour", "checkout_hour"):
        if field in form:
            # 0397: the page does arithmetic on these; text here crashed it.
            draft[field] = _hour_or_none(_form_str(form, field))
    copy_ctx = {
        "copy_property_peers": [
            row for row in access.apartments(request) if row["id"] != apartment["id"]
        ],
        "copy_from_id": None,
        "property_prefill": {},
        "copied_from_name": None,
    }
    from .onboarding_wizard import refuse_setup_save

    wizard = refuse_setup_save(
        request,
        apartment,
        form,
        address_errors=address_errors or {},
        operator_error=operator_error,
    )
    if wizard:
        return wizard
    extra = {
        "property_view": "settings",
        "settings_section": "property",
        "address_errors": address_errors or {},
        "shared_time_error": shared_time_error,
    }
    save_errors = [_save_error("basics", name) for name in (address_errors or {})]
    if operator_error:
        save_errors.append(
            _save_error(
                "basics",
                "data_controller_entity_id"
                if operator_error == "flash.error.no_such_controller"
                else "legal_entity_id",
            )
        )
    if shared_time_error:
        save_errors.append(_save_error("basics", "checkin_hour"))
    if lock_times_error:
        save_errors.append(_save_error("lock", "lock_checkin_hour"))
    extra["save_errors"] = save_errors
    if lock_times_error:
        # 0397: door codes need both times; stay on the Door lock tab with
        # the switch and the lock the host chose.
        draft["lock_id"] = _form_str(form, "lock_id") or draft.get("lock_id")
        extra.update(
            {
                "settings_section": "lock",
                "lock_times_error": True,
                "door_switch_posted": _form_str(form, "door_codes") == "1",
            }
        )
    return _render_apartment_detail(
        request,
        draft,
        copy_ctx,
        operator_error=operator_error,
        extra=extra,
        status_code=400
        if (operator_error or address_errors or shared_time_error or lock_times_error)
        else 200,
    )


def _fee_save_errors(link_error: bool, operator_account_error: bool, rate_error: bool, setup_flash: Optional[str]):
    """1024: the failed stay-fee fields, in page order, for the summary above the Save bar."""
    if setup_flash:
        return []
    errors = []
    if not (link_error or operator_account_error or rate_error):
        errors.append(_save_error("fee", "stay_fee_council_account"))
    if operator_account_error:
        errors.append(_save_error("fee", "stay_fee_guest_operator_account"))
    if link_error:
        errors.append(_save_error("fee", "stay_fee_guest_revolut_link"))
    if rate_error:
        errors.append(_save_error("fee", "stay_fee_collect"))
    return errors


def refuse_fee_save(request: Request, apartment: Dict[str, Any], form, *, link_error: bool = False, operator_account_error: bool = False, rate_error: bool = False, setup_flash: Optional[str] = None):
    """0077: show the one fee editor again with what the host typed and the error.

    Used by the property save; nothing is written.
    """
    from .onboarding_wizard import render_wizard, wizard_setup_prefix

    draft = dict(apartment)
    submitted = _property_draft(form)
    for field in APARTMENT_TEXT_FIELDS:
        if field in form:
            draft[field] = submitted[field]
    for key in ("legal_entity_id", "data_controller_entity_id"):
        if key in form:
            draft[key] = submitted[key]
    fee_draft = stay_fee_routes.fee_form_values(form)
    fee_draft.pop(stay_fee_routes.FEE_ACCOUNT_RAW, None)
    fee_draft.pop(stay_fee_routes.GUEST_LINK_RAW, None)
    fee_draft.pop(stay_fee_routes.GUEST_OPERATOR_ACCOUNT_RAW, None)
    account_draft = stay_fee_routes.fee_account_draft(form)
    draft.update(fee_draft)
    entities = access.entities(request)
    operator_entity = next(
        (row for row in entities if row["id"] == draft["legal_entity_id"]),
        None,
    )
    operator_draft = (
        _form_str(form, "stay_fee_guest_operator_account")
        if "stay_fee_guest_operator_account" in form
        else ""
    )
    guest_pay_operator = stay_fee_routes.guest_pay_operator_context(
        draft, operator_entity, draft_account=operator_draft,
    )
    if "stay_fee_council_account" in form:
        draft["stay_fee_council_account"] = _form_str(form, "stay_fee_council_account")
        draft["stay_fee_council_iban"] = None
    return_to = _form_str(form, "return_to")
    if return_to.startswith(wizard_setup_prefix(apartment["id"])):
        return render_wizard(
            request,
            apartment["id"],
            "stay_fee",
            extra={
                "draft": draft,
                "fee_account": account_draft,
                "fee_account_error": not link_error and not operator_account_error and not rate_error and not setup_flash,
                "fee_link_error": link_error,
                "fee_rate_error": rate_error,
                "fee_operator_account_error": operator_account_error,
                "guest_pay_operator": guest_pay_operator,
            },
            status_code=400,
        )
    copy_ctx = {
        "copy_property_peers": [
            row for row in access.apartments(request) if row["id"] != apartment["id"]
        ],
        "copy_from_id": None,
        "property_prefill": {},
        "copied_from_name": None,
    }
    return _render_apartment_detail(
        request,
        draft,
        copy_ctx,
        extra={
            "property_view": "settings",
            "settings_section": "reporting",
            "account": account_draft,
            "save_errors": _fee_save_errors(link_error, operator_account_error, rate_error, setup_flash),
            "fee_account_error": not link_error and not operator_account_error and not rate_error and not setup_flash,
            "fee_link_error": link_error,
            "fee_rate_error": rate_error,
            "fee_operator_account_error": operator_account_error,
            "guest_pay_operator": guest_pay_operator,
            "flash_error": _flash(
                request,
                "flash.stay_fees.link_invalid"
                if link_error
                else setup_flash
                if setup_flash
                else (
                    "flash.stay_fees.operator_account_required"
                    if operator_account_error
                    else "flash.stay_fees.account_invalid"
                ),
            ),
            "fee_return_to": stay_fee_routes.fee_return_path(
                _form_str(form, "fee_return_to"), apartment["id"]
            ),
        },
        status_code=400,
    )


@router.post("/apartments/{apartment_id}/door-codes")
async def apartment_door_codes(apartment_id: int, request: Request):
    """0954: the Turn on / Turn off buttons in the Smart lock section. No JavaScript."""
    guard = auth.require_login(request)
    if guard:
        return guard
    apartment = access.apartment(request, apartment_id)
    if not apartment or not ttlock.allowed_for(apartment["owner_user_id"]):
        return _back("/apartments", err=_flash(request, "flash.error.smart_locks_unavailable"))
    form = await request.form()
    here = f"/apartments/{apartment_id}?view=settings&section=lock#sec-lock"
    owner_id = apartment["owner_user_id"]
    mode = _form_str(form, "mode")
    if mode == "off":
        # Keeps lock_id and every issued code; only new codes stop.
        db.update("apartment", apartment_id, {"lock_provider": None})
        db.audit("door_codes_off", f"apartment={apartment_id}")
        return _back(here)
    if mode != "on":
        return _back(here)
    ctx = _door_code_context(apartment, apartment_id)
    if ctx is None:
        return _back(here, err=_flash(request, "flash.error.smart_locks_unavailable"))
    lock_id = apartment["lock_id"] or ctx["default_lock_id"]
    if not lock_id or lock_id not in [lock["lock_id"] for lock in ctx["locks"]]:
        return _back(here, err=_flash(request, "flash.error.door_code_lock"))
    if _properties_using_lock(owner_id, lock_id, apartment_id):
        return _back(here, err=_flash(request, "flash.error.door_code_lock_taken"))
    if apartment["checkin_hour"] is None or apartment["checkout_hour"] is None:
        return _back(here, err=_flash(request, "why.times_missing"))
    db.update("apartment", apartment_id, {"lock_provider": "ttlock", "lock_id": lock_id})
    db.audit("door_codes_on", f"apartment={apartment_id}")
    return _back(here)


@router.post("/apartments/{apartment_id}")
async def apartment_update(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    rejected, _address_mismatch = _save_apartment_form(apartment_id, request, form)
    if rejected:
        return rejected
    # 0209: the stay-fee signature is saved to the property's operator.
    if _form_str(form, "fee_signature_section") == "1":
        saved = access.apartment(request, apartment_id)
        entity = (
            access.entity(request, saved["legal_entity_id"])
            if saved and saved["legal_entity_id"] else None
        )
        if entity:
            signature = await _signature_payload(form)
            if signature is None:
                back = (
                    property_setup.wizard_url(apartment_id, "stay_fee")
                    if _form_str(form, "setup_step") == "stay_fee"
                    else f"/apartments/{apartment_id}?view=settings&section=reporting#stay-fee-settings"
                )
                return _back(back, err=_flash(request, "flash.entities.signature_invalid"))
            if signature:
                db.update("legal_entity", entity["id"], signature)
    # "Saved." said nothing about whether the property can actually report, so
    # the confirmation names what is still missing, or says there is nothing.
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    missing = _missing_report_labels(request, _apartment_issues(apartment))
    if missing:
        msg = _flash(request, "flash.apartments.saved", fields=", ".join(missing))
    else:
        msg = _flash(request, "flash.apartments.saved_ready")
    fee_back = stay_fee_routes.fee_return_after_save(apartment, _form_str(form, "fee_return_to"))
    if fee_back:
        return _back(fee_back, msg=_flash(request, "flash.stay_fees.saved"))
    return_to = _form_return_to(form, f"/apartments/{apartment_id}")
    wizard_response = _setup_after_save(
        request, apartment_id, form, return_to, saved_message=msg
    )
    if wizard_response is not None:
        return wizard_response
    # 1024: ?saved=1 lets the page show "Saved" beside the Save bar instead of a toast.
    path, hash_, fragment = return_to.partition("#")
    path += ("&" if "?" in path else "?") + "saved=1"
    # 1085: values confirmed from the police letter. The read-only connection
    # test runs once, and only when the password was typed in this same save:
    # a new login with the old password could lock the police account.
    letter_listed, _letter_unticked = police_letter.confirmed_fields(form)
    if letter_listed and not _form_str(form, "setup_step"):
        if not _form_str(form, "uby_ws_password"):
            return _back(
                path + "#ubyport",
                msg=_flash(request, "flash.apartments.letter_saved_untested"),
            )
        outcome = await _run_connection_test(request, apartment_id, apartment)
        if outcome == "ok":
            property_setup.mark_tested(apartment_id)
            return _back(path + "#ubyport", msg=_flash(request, "flash.apartments.letter_test_ok"))
        if outcome == "auth":
            return _back(path + "#ubyport", err=_flash(request, "flash.error.letter_test_failed"))
        return _back(path + "#ubyport", err=_flash(request, "flash.error.letter_test_unreachable"))
    return _back(path + hash_ + fragment, msg=msg)


def _lock_section_refusal(request: Request, apartment_id: int, form, error_key: str):
    """A door-lock save that cannot be stored. The wizard stays on its step."""
    if _form_str(form, "setup_step") == "door_lock":
        # 0400: keep what the host chose, so a refusal never wipes the step.
        lock_draft = {
            "checkin_hour": _form_str(form, "checkin_hour"),
            "checkout_hour": _form_str(form, "checkout_hour"),
            "enabled": _form_str(form, "door_codes") == "1",
        }
        return _wizard_rerender(
            request,
            apartment_id,
            "door_lock",
            notice=_flash(request, error_key),
            status_code=400,
            extra={"lock_draft": lock_draft},
        ), False
    return _back(
        f"/apartments/{apartment_id}?view=settings&section=lock#door-code",
        err=_flash(request, error_key),
    ), False


def _wizard_police_format_errors(apartment, payload, password: str) -> Dict[str, str]:
    """Non-empty police fields that fail the format check. Empty ones stay 'still missing'."""
    probe = dict(apartment)
    for field in ("uby_idub", "uby_mark", "uby_name", "uby_contact", "uby_ws_user"):
        if field in payload:
            probe[field] = payload[field]
    probe["uby_ws_password"] = password or (
        db.decrypt_secret(apartment["uby_ws_password_enc"]) if apartment["uby_ws_password_enc"] else ""
    )
    errors: Dict[str, str] = {}
    for issue in validation.errors_only(validation.validate_apartment(probe)):
        if issue.field not in ("uby_idub", "uby_mark", "uby_name", "uby_contact"):
            continue
        if not (probe.get(issue.field) or "").strip():
            continue
        errors.setdefault(issue.field, issue.message)
    return errors


def _wizard_rerender(request: Request, apartment_id: int, step: str, *, notice: str = "", status_code: int = 200, extra=None):
    from .onboarding_wizard import render_wizard

    payload = dict(extra or {})
    if notice:
        payload["setup_notice"] = notice
    return render_wizard(request, apartment_id, step, extra=payload, status_code=status_code)


def _setup_after_save(
    request: Request,
    apartment_id: int,
    form,
    return_to: str,
    *,
    saved_message: str = "",
) -> Optional[Response]:
    """A wizard save advances only when that step is actually resolved.

    An unresolved step is rendered again with the missing-fields message on the
    page. Finishing (/done) happens only when no required step is still open.
    """
    from .onboarding_wizard import wizard_return_to, wizard_setup_prefix

    if not str(return_to).startswith(wizard_setup_prefix(apartment_id)):
        return None
    stored = property_setup.load(apartment_id)
    step = _form_str(form, "setup_step")
    if stored and (stored["finished"] or stored["hidden"]):
        return _back(return_to, msg=saved_message)
    if step not in property_setup.STEPS:
        return _back(return_to, msg=saved_message)
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return None
    bundle = _setup_guide_bundle(apartment)
    facts_payload = bundle["facts_payload"]
    facts_row = bundle["facts_row"]
    report_complete = bundle["report_complete"]
    lock_available = bundle["lock_available"]
    feeds = bundle["feeds"]
    issues = _apartment_issues(apartment)
    if step == "police" and "automation_mode" in form:
        # 0884: saving the police step answers the automation question too.
        property_setup.mark(apartment_id, "automation", "done")
    if step == "property" and property_setup.property_details_complete(apartment):
        property_setup.mark(apartment_id, step, "done")
    elif step == "police" and report_complete:
        property_setup.mark(apartment_id, step, "done")
    elif step == "stay_fee" and int(apartment["stay_fee_rate_czk"] or 0) > 0:
        property_setup.mark(apartment_id, step, "done")
    elif step == "door_lock" and apartment["lock_provider"] == "ttlock":
        property_setup.mark(apartment_id, step, "done")
    elif step == "automation":
        property_setup.mark(apartment_id, step, "done")
    state = property_setup.load(apartment_id) or property_setup.legacy_state()
    path = return_to.split("?", 1)[0].rstrip("/")
    if path.endswith("/done") or step == "automation":
        if property_setup.wizard_unresolved(
            apartment, state, facts_payload, lock_available=lock_available
        ):
            guide = property_setup.current(
                apartment,
                state,
                feeds=len(feeds),
                report_complete=report_complete,
                lock_available=lock_available,
                stays=facts_row["stays"],
                guests_registered=facts_row["guests_registered"],
            )
            target = guide["url"] if guide else wizard_return_to(apartment_id, "police")
            return _back(target)
        property_setup.finish(apartment_id)
        return _back(
            wizard_return_to(apartment_id, "done"),
            msg=_flash(request, "flash.setup.complete"),
        )
    status = property_setup.step_status(step, state, apartment, facts_payload)
    if status not in ("done", "skipped", "not_needed"):
        missing = _missing_report_labels(request, issues)
        if step == "door_lock":
            notice = _flash(request, "flash.error.door_code_lock")
        elif missing:
            notice = _flash(request, "flash.apartments.saved", fields=", ".join(missing))
        else:
            notice = _flash(
                request,
                "flash.apartments.saved",
                fields=_host_text(request, f"wizard.step.{step}"),
            )
        return _wizard_rerender(request, apartment_id, step, notice=notice)
    return _back(return_to, msg=saved_message)


_ADDRESS_ONLY_FIELDS = (
    "addr_okres",
    "addr_obec",
    "addr_obec_cast",
    "addr_street",
    "addr_house_no",
    "addr_orient_no",
    "addr_zip",
)


def _property_hour_changes(form, apartment: Dict[str, Any]) -> tuple[Dict[str, Any], Optional[str]]:
    """Parse only shared-hour fields actually posted by their owning form."""
    values: Dict[str, Any] = {}
    for name in ("checkin_hour", "checkout_hour"):
        if name not in form:
            continue
        raw = _form_str(form, name)
        if raw in (None, ""):
            values[name] = None
            continue
        try:
            value = int(raw)
        except (TypeError, ValueError):
            return {}, "flash.error.door_code_hours"
        if not 0 <= value <= 23:
            return {}, "flash.error.door_code_hours"
        values[name] = value
    return values, None


def _with_lock_tab_hours(form, apartment) -> Any:
    """0414: the Door lock tab posts its own time pickers (lock_checkin_hour,
    lock_checkout_hour) in the same form as the Property tab's. A value the
    host changed there wins; otherwise the Property tab's value stands."""
    overrides: Dict[str, str] = {}
    for name in ("checkin_hour", "checkout_hour"):
        lock_name = f"lock_{name}"
        if lock_name not in form:
            continue
        lock_value = _form_str(form, lock_name)
        saved = "" if apartment[name] is None else str(apartment[name])
        if name not in form or lock_value != saved:
            overrides[name] = lock_value
    if not overrides:
        return form
    items = [(key, value) for key, value in form.multi_items() if key not in overrides]
    items.extend(overrides.items())
    return FormData(items)


def _save_apartment_form(apartment_id: int, request: Request, form) -> tuple[Optional[Response], bool]:
    """Persist the property form, or return the redirect that rejects it.

    Split out of ``apartment_update`` because the credentials test has to be
    able to save the values the host just typed before it uses them.
    """
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment")), False
    form = _with_lock_tab_hours(form, apartment)
    if _form_str(form, "setup_step") in property_setup.RETIRED_STEPS:
        # 0884: a page left open from the old eight-step wizard saves nothing.
        from .onboarding_wizard import wizard_return_to

        return _back(wizard_return_to(apartment_id, "done")), False
    setup_step = _wizard_setup_step(form)
    if setup_step:
        payload = _wizard_step_payload(form, setup_step)
    else:
        payload = _apartment_payload(form)
        # 0088: an ordinary save never switches a property off; archived stays off.
        payload["active"] = 0 if apartment["archived_at"] else 1
        if "automation_mode" not in form:
            for key in ("automation_mode", "submit_after_hours", "default_purpose"):
                payload.pop(key, None)
    apartment_data = dict(apartment)
    owns_shared_hours = not setup_step or setup_step == "property" or (
        setup_step == "door_lock" and any(
            name in form for name in ("checkin_hour", "checkout_hour")
        )
    )
    hour_values, hour_error = (
        _property_hour_changes(form, apartment_data) if owns_shared_hours else ({}, None)
    )
    # 0210: wizard step 1 needs both times; a blank posted select is refused.
    if not hour_error and setup_step == "property" and any(
        name in form and hour_values.get(name) is None for name in ("checkin_hour", "checkout_hour")
    ):
        hour_error = "flash.error.times_required"
    if hour_error:
        if setup_step == "door_lock":
            return _lock_section_refusal(request, apartment_id, form, hour_error)
        if setup_step:
            draft = dict(apartment_data)
            draft.update({key: value for key, value in _property_draft(form).items() if key in form})
            for field in ("checkin_hour", "checkout_hour"):
                if field in form:
                    draft[field] = _form_str(form, field)
            return _wizard_rerender(
                request, apartment_id, "property", notice=_flash(request, hour_error),
                status_code=400, extra={"draft": draft},
            ), False
        return _refuse_apartment_save(
            request, apartment, form, None, shared_time_error=hour_error
        ), False
    edits_lock = (
        _form_str(form, "door_code_section") == "1"
        and ttlock.allowed_for(apartment_data["owner_user_id"])
        and (not setup_step or setup_step == "door_lock")
    )
    turn_off_codes = edits_lock and "door_codes_fields" in form and _form_str(form, "door_codes") != "1"
    enable_codes = edits_lock and _form_str(form, "door_codes") == "1"
    lock_will_be_enabled = enable_codes or (
        apartment_data.get("lock_provider") == "ttlock" and not turn_off_codes
    )
    effective_hours = {
        name: hour_values[name] if name in hour_values else apartment_data.get(name)
        for name in ("checkin_hour", "checkout_hour")
    }
    should_validate_hours = lock_will_be_enabled and bool(hour_values or enable_codes)
    if should_validate_hours:
        valid_pair = True
        for value in effective_hours.values():
            try:
                valid_pair = valid_pair and value is not None and 0 <= int(value) <= 23
            except (TypeError, ValueError):
                valid_pair = False
        if not valid_pair:
            if setup_step == "door_lock":
                return _lock_section_refusal(request, apartment_id, form, "flash.error.door_code_hours")
            if setup_step:
                draft = dict(apartment_data)
                draft.update({key: value for key, value in _property_draft(form).items() if key in form})
                draft.update({name: _form_str(form, name) for name in hour_values if name in form})
                return _wizard_rerender(
                    request, apartment_id, "property", notice=_flash(request, "flash.error.door_code_hours"),
                    status_code=400, extra={"draft": draft},
                ), False
            from_lock_tab = "section=lock" in _form_str(form, "return_to")
            return _refuse_apartment_save(
                request,
                apartment,
                form,
                None,
                shared_time_error=None if from_lock_tab else "flash.error.door_code_hours",
                lock_times_error=from_lock_tab,
            ), False
    if owns_shared_hours:
        payload.update(hour_values)
    if "operator_refresh" in form:
        return _refuse_apartment_save(request, apartment, form, None), False
    if not setup_step or setup_step == "property":
        operator_error = _property_operator_error(request, form, payload)
        if operator_error:
            return _refuse_apartment_save(request, apartment, form, operator_error), False
        if "data_controller_entity_id" not in form:
            # A form without the controller selector must not clear an override.
            payload.pop("data_controller_entity_id", None)
        elif payload.get("data_controller_entity_id") == payload.get("legal_entity_id"):
            payload["data_controller_entity_id"] = None
    elif "legal_entity_id" in form:
        probe = dict(apartment)
        raw_entity = _form_str(form, "legal_entity_id")
        try:
            probe["legal_entity_id"] = int(raw_entity) if raw_entity else apartment.get("legal_entity_id")
        except (TypeError, ValueError):
            probe["legal_entity_id"] = None
        operator_error = _property_operator_error(request, form, probe)
        if operator_error:
            from .onboarding_wizard import refuse_setup_save

            refused = refuse_setup_save(request, apartment, form, operator_error=operator_error)
            if refused:
                return refused, False
    if setup_step == "police":
        _apply_police_defaults(payload, access.entities(request))
    elif not setup_step:
        _apply_police_defaults(payload, access.entities(request))
    address_mismatch = False
    if not setup_step:
        for field in _ADDRESS_ONLY_FIELDS:
            if field not in form:
                # A section form without address inputs must not blank the address.
                payload.pop(field, None)
        if "addr_obec" not in form:
            # 0204: no town posted, so the guest-facing city stays as it is.
            payload.pop("city_en", None)
    if setup_step == "property" or (
        not setup_step and any(field in form for field in _ADDRESS_ONLY_FIELDS)
    ):
        # The address stays complete once the property exists: a Settings save
        # that clears or breaks it is refused with the typed values kept.
        merged = dict(apartment)
        merged.update({field: payload[field] for field in _ADDRESS_ONLY_FIELDS if field in payload})
        address_errors = _create_address_errors(merged)
        if address_errors:
            return _refuse_apartment_save(request, apartment, form, None, address_errors), False
    if setup_step == "police" and "automation_mode" in form:
        timing_error = automation_choice_error(form)
        if timing_error:
            from .onboarding_wizard import refuse_setup_save

            refused = refuse_setup_save(request, apartment, form, operator_error=timing_error)
            if refused:
                return refused, False
    password = _form_str(form, "uby_ws_password")
    if setup_step == "police":
        police_errors = _wizard_police_format_errors(apartment, payload, password)
        if police_errors:
            from .onboarding_wizard import refuse_setup_save

            refused = refuse_setup_save(
                request, apartment, form, police_errors=police_errors
            )
            if refused:
                return refused, False
    if password and (not setup_step or setup_step == "police"):
        payload["uby_ws_password_enc"] = db.encrypt_secret(password)
    pin_raw = _form_str(form, "permalink_pin")
    if pin_raw and not setup_step:
        pin = auth.normalise_permalink_pin(pin_raw)
        if not pin or len(pin) != 6:
            return _back(f"/apartments/{apartment_id}", err=_flash(request, "flash.error.pin_six_digits")), False
        payload["permalink_pin"] = pin
    if setup_step in ("", "stay_fee"):
        try:
            stay_fee_routes.apply_fee_account(payload)
            stay_fee_routes.check_guest_pay_setup(apartment, payload)
            stay_fee_routes.apply_guest_operator_account(apartment, form, payload, request)
        except ValueError as exc:
            msg = str(exc)
            link_error = msg == stay_fee_routes.GUEST_LINK_INVALID
            operator_account_error = msg == stay_fee_routes.GUEST_OPERATOR_ACCOUNT_INVALID
            rate_error = msg == stay_fee_routes.GUEST_RATE_REQUIRED
            setup_flash = stay_fee_routes.GUEST_SETUP_FLASH.get(msg)
            return refuse_fee_save(
                request,
                apartment,
                form,
                link_error=link_error,
                operator_account_error=operator_account_error,
                rate_error=rate_error,
                setup_flash=setup_flash,
            ), False
    # AR-18: the refused-login pause exists so the police account is not
    # hammered every ten minutes. Only replacing the credentials may lift it;
    # renaming the property or moving the PIN must not resume the retries.
    credentials_changed = False
    if setup_step == "police":
        credentials_changed = bool(password) or (
            (payload.get("uby_ws_user") or "") != (apartment["uby_ws_user"] or "")
        )
    elif not setup_step:
        credentials_changed = bool(password) or (
            (payload.get("uby_ws_user") or "") != (apartment["uby_ws_user"] or "")
        )
    prior_lock_provider = apartment["lock_provider"]
    if edits_lock:
        owner_id = apartment["owner_user_id"]
        if _form_str(form, "door_codes") == "1":
            allowed_ids = [
                lock["lock_id"]
                for lock in ttlock.locks_of(ttlock.account_for(owner_id))
            ]
            lock_id = _form_str(form, "lock_id")
            if lock_id not in allowed_ids:
                return _lock_section_refusal(
                    request, apartment_id, form, "flash.error.door_code_lock"
                )
            newly_chosen = (
                apartment["lock_provider"] != "ttlock" or apartment["lock_id"] != lock_id
            )
            if newly_chosen and _properties_using_lock(owner_id, lock_id, apartment_id):
                return _lock_section_refusal(
                    request, apartment_id, form, "flash.error.door_code_lock_taken"
                )
            payload.update(
                {
                    "lock_provider": "ttlock",
                    "lock_id": lock_id,
                }
            )
        elif "door_codes_fields" in form:
            # The tick box is on the page. Unticked means off. The same
            # hidden door_code_section is posted when the box is missing
            # (no account, no locks); that must not switch codes off.
            payload["lock_provider"] = None
            if _form_str(form, "lock_id"):
                payload["lock_id"] = _form_str(form, "lock_id")
    db.update("apartment", apartment_id, payload)
    if "stay_fee_rate_czk" in payload:
        # 1028: a changed rate gets a dated row; earlier nights keep the old rate.
        stay_fee_routes.record_rate_change(apartment_id, payload["stay_fee_rate_czk"], form,
                                           previous=apartment["stay_fee_rate_czk"])
    if credentials_changed:
        alerts.resolve(f"ubyport_auth_failed:{apartment_id}")
    if (payload.get("internal_name") or "") != (apartment["internal_name"] or ""):
        # 0096: the readable part of the guest link follows the name; every
        # earlier link keeps redirecting to the current one.
        guest_slug.follow_name(db.query_one("SELECT * FROM apartment WHERE id = ?", (apartment_id,)))
    db.audit("apartment_updated", f"id={apartment_id}")
    stay_fee.reconcile_no_pay_way_alert(apartment_id)
    if "lock_provider" in payload and payload["lock_provider"] != prior_lock_provider:
        if payload["lock_provider"] == "ttlock":
            db.audit("door_codes_on", f"apartment={apartment_id}")
        else:
            db.audit("door_codes_off", f"apartment={apartment_id}")
    return None, address_mismatch

@router.post("/apartments/{apartment_id}/regenerate-pin")
async def regenerate_pin(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    pin = auth.new_permalink_pin()
    db.update("apartment", apartment_id, {"permalink_pin": pin})
    db.audit("pin_rotated", f"apartment={apartment_id}")
    # The PIN itself stays out of the flash: ?msg= lands in browser history and
    # access logs, and the guest link card already shows the new PIN.
    return_to = _form_return_to(form, f"/apartments/{apartment_id}?view=settings&section=guests#communication")
    if return_to == "/apartments":
        # 0098: New PIN on the Properties summary row; safe_local_path drops
        # the fragment, so land back on that row's section.
        return_to = _PROPERTY_SUMMARIES
    return _back(return_to, msg=_flash(request, "flash.apartments.pin_rotated"))


_PROPERTY_SUMMARIES = "/apartments#property-summaries"


def _wants_json(request: Request) -> bool:
    return "application/json" in (request.headers.get("accept") or "").lower()


@router.post("/apartments/{apartment_id}/automation-timing")
async def automation_timing_save(apartment_id: int, request: Request):
    """0098: inline "When to send to UbyPort" on Properties.

    A scoped entry point to the Automation save: it writes only the two timing
    columns, through the same normaliser (_automation_timing_values) the
    Settings → Automation form uses. Default purpose and every other field are
    untouched. Same login, CSRF and ownership checks as the property save.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    as_json = _wants_json(request)
    apartment = access.apartment(request, apartment_id)

    def refuse(key: str, status: int):
        message = _flash(request, key)
        if as_json:
            return JSONResponse({"ok": False, "error": str(message)}, status_code=status)
        if _form_str(form, "setup_step") == "automation":
            return _wizard_rerender(
                request,
                apartment_id,
                "automation",
                notice=message,
                status_code=status,
                extra={
                    "draft": {
                        "automation_mode": _form_str(form, "automation_mode"),
                        "submit_after_hours": _form_str(form, "submit_after_hours"),
                    }
                },
            )
        return _back(_PROPERTY_SUMMARIES, err=message)

    if not apartment:
        return refuse("flash.error.no_such_apartment", 404)
    mode = _form_str(form, "automation_mode")
    if mode not in reporting.AUTOMATION_MODES:
        return refuse("flash.properties.timing_invalid", 400)
    if mode == "scheduled":
        # The Automation editor clamps silently; an inline save that would
        # store something other than what was typed is refused instead.
        hours = _form_int(form, "submit_after_hours")
        if hours is None or not 1 <= hours <= 48:
            return refuse("flash.properties.timing_hours", 400)
    values = _automation_timing_values(form)
    db.update("apartment", apartment_id, values)
    db.audit("apartment_updated", f"id={apartment_id}")
    message = _flash(request, "flash.properties.timing_saved")
    if as_json:
        return JSONResponse({"ok": True, "message": str(message), **values})
    return_to = _form_return_to(form, _PROPERTY_SUMMARIES, keep_fragment=True)
    wizard_response = _setup_after_save(
        request, apartment_id, form, return_to, saved_message=message
    )
    if wizard_response is not None:
        return wizard_response
    return _back(return_to, msg=message)


@router.post("/apartments/{apartment_id}/regenerate-link")
async def regenerate_link(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    db.update(
        "apartment",
        apartment_id,
        {
            "permalink_token": auth.new_permalink_token(),
            "permalink_pin": auth.new_permalink_pin(),
        },
    )
    # The old slugs go with the old token: one that still redirected would hand
    # the new link to whoever holds the leaked one.
    guest_slug.rotate(apartment_id)
    db.audit("permalink_rotated", f"apartment={apartment_id}")
    return _back(
        _form_return_to(form, f"/apartments/{apartment_id}?view=settings&section=guests#communication"),
        msg=_flash(request, "flash.apartments.guest_link"),
    )


UBYPORT_TEXT_FIELDS = (
    "uby_idub",
    "uby_mark",
    "uby_name",
    "uby_contact",
    "uby_ws_user",
)

# The property form posts these; the bare test button posts none of them. That
# is how the credentials test tells "test what I typed" from "test what is
# saved" without a second route.
UBYPORT_CREDENTIAL_FIELDS = UBYPORT_TEXT_FIELDS + ("uby_ws_password",)


def _posted_credentials(form) -> bool:
    return any(_form_str(form, field) for field in UBYPORT_CREDENTIAL_FIELDS)


@router.post("/apartments/{apartment_id}/archive")
async def archive_apartment(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    if apartment["archived_at"]:
        return _back(f"/apartments/{apartment_id}", err=_flash(request, "flash.error.already_archived"))
    form = await request.form()
    return_to = _form_return_to(form, "/apartments")
    db.update(
        "apartment",
        apartment_id,
        {"archived_at": db.utcnow(), "active": 0},
    )
    db.audit("apartment_archived", f"id={apartment_id}")
    return _back(return_to, msg=_flash(request, "flash.apartments.archived", name=apartment["internal_name"]))


@router.post("/apartments/{apartment_id}/unarchive")
async def unarchive_apartment(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, f"/apartments/{apartment_id}")
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    if not apartment["archived_at"]:
        return _back(return_to, err=_flash(request, "flash.error.not_archived"))
    db.update(
        "apartment",
        apartment_id,
        {"archived_at": None, "active": 1},
    )
    db.audit("apartment_unarchived", f"id={apartment_id}")
    return _back(return_to, msg=_flash(request, "flash.apartments.restored"))


def _feed_already_added(apartment_id: int, url: str) -> str:
    """The name of this owner's property that already has ``url``, or "".

    One booking calendar belongs to one property: the same link on two of the
    owner's properties turns every booking into two stays and two police
    filings. Only this owner's properties are checked, never other users'.
    """
    apartment = db.query_one("SELECT owner_user_id FROM apartment WHERE id = ?", (apartment_id,))
    if not apartment:
        return ""
    row = db.query_one(
        "SELECT a.id, a.internal_name FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id "
        f"WHERE {db.null_safe_eq('a.owner_user_id')} AND f.url = ? ORDER BY a.id LIMIT 1",
        (apartment["owner_user_id"], url),
    )
    if not row:
        return ""
    return row["internal_name"] or f"#{row['id']}"



# 0089: a calendar always names its platform. One allowlist, shared with the
# setup wizard; the stored label is the readable platform, never a logo key.
CALENDAR_PLATFORMS = (
    ("booking", "Booking.com"),
    ("airbnb", "Airbnb"),
    ("vrbo", "Vrbo"),
    ("agoda", "Agoda"),
    ("echalupy", "e-chalupy"),
    ("other", ""),
)
_PLATFORM_NAMES = {key: name for key, name in CALENDAR_PLATFORMS if name}
# Readable names for platforms recognised from an old feed's URL (display only).
_DETECTED_PLATFORM_NAMES = {
    **_PLATFORM_NAMES,
    "expedia": "Expedia",
    "tripadvisor": "Tripadvisor",
    "trip": "Trip.com",
    "google": "Google Calendar",
    "apple": "iCloud",
}
_PLATFORM_OTHER_MAX = 80
_FEED_NAME_MAX = 100


def _has_control_chars(value: str) -> bool:
    return any(ord(ch) < 32 or 127 <= ord(ch) < 160 for ch in value)


def _calendar_platform(platform: str, other: str, own_name: str) -> tuple[Dict[str, str], Dict[str, str]]:
    """Validate the chosen platform and optional name.

    Returns ``({"label", "own_name"}, errors)`` where errors maps a form field
    to an i18n key. Nothing is guessed from the URL: the host chooses.
    """
    errors: Dict[str, str] = {}
    platform = (platform or "").strip()
    other = (other or "").strip()
    own_name = (own_name or "").strip()
    label = ""
    if platform == "other":
        if not other:
            errors["label_other"] = "calendar.error.other_required"
        elif len(other) > _PLATFORM_OTHER_MAX or _has_control_chars(other):
            errors["label_other"] = "calendar.error.other_invalid"
        else:
            label = other
    elif platform in _PLATFORM_NAMES:
        label = _PLATFORM_NAMES[platform]
    else:
        errors["label"] = "calendar.error.platform_required"
    if own_name and (len(own_name) > _FEED_NAME_MAX or _has_control_chars(own_name)):
        errors["own_name"] = "calendar.error.name_invalid"
    return {"label": label, "own_name": own_name or label}, errors


def _feed_display(feed: Dict[str, Any], request: Request) -> Dict[str, Any]:
    """Readable name and portal for a stored feed, old unlabeled rows included."""
    label = (feed.get("label") or "").strip()
    detected = _DETECTED_PLATFORM_NAMES.get(icalsync.platform_of(feed.get("url") or ""), "")
    shown = dict(feed)
    shown["display_name"] = (
        (feed.get("own_name") or "").strip()
        or label
        or detected
        or _host_text(request, "calendar.fallback_name")
    )
    shown["display_portal"] = label or detected or _host_text(request, "calendar.platform.other")
    return shown


def _feed_form_draft(form) -> Dict[str, str]:
    return {
        "label": _form_str(form, "label"),
        "label_other": _form_str(form, "label_other"),
        "own_name": _form_str(form, "own_name"),
        "url": _form_str(form, "url"),
    }


@router.post("/apartments/{apartment_id}/feeds")
async def add_feed(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    if not access.apartment(request, apartment_id):
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    form = await request.form()
    draft = _feed_form_draft(form)
    values, errors = _calendar_platform(draft["label"], draft["label_other"], draft["own_name"])
    url = draft["url"].strip()
    if not url:
        errors["url"] = "calendar.error.url_required"
    elif not errors:
        # The DNS-resolving safety check runs only once the platform is valid.
        from ..feed_url import FeedUrlError, validate_calendar_url

        try:
            url = validate_calendar_url(url)
        except FeedUrlError as exc:
            errors["url"] = exc.key
    feed_errors = {field: _host_text(request, key) for field, key in errors.items()}
    if not errors:
        already = _feed_already_added(apartment_id, url)
        if already:
            feed_errors["url"] = _host_text(request, "flash.error.feed_duplicate", property=already)
    return_to = _form_return_to(form, f"/apartments/{apartment_id}?view=bookings#calendars")
    if feed_errors:
        from .onboarding_wizard import render_wizard, wizard_setup_prefix

        if return_to.startswith(wizard_setup_prefix(apartment_id)):

            return render_wizard(
                request,
                apartment_id,
                "calendar",
                extra={"feed_draft": draft, "feed_errors": feed_errors},
                status_code=400,
            )
        return _render_property_detail(
            apartment_id,
            request,
            extra={"feed_draft": draft, "feed_errors": feed_errors, "property_view": "bookings"},
            status_code=400,
        )
    db.insert(
        "ical_feed",
        {
            "apartment_id": apartment_id,
            "url": url,
            "label": values["label"],
            "own_name": values["own_name"],
            "active": 1,
            "created_at": db.utcnow(),
        },
    )
    totals = await run_in_threadpool(icalsync.sync_all, apartment_id)
    if totals["errors"]:
        from .onboarding_wizard import wizard_setup_prefix

        err = _flash(request, "flash.error.feed_added_unreadable")
        if return_to.startswith(wizard_setup_prefix(apartment_id)):
            step = _wizard_setup_step(form) or "calendar"
            if step not in property_setup.STEPS:
                step = "calendar"
            return _back(property_setup.wizard_url(apartment_id, step), err=err)
        return _back(
            f"/apartments/{apartment_id}?view=bookings#calendars",
            err=err,
        )
    return _back(
        return_to,
        msg=_flash_plural(request, "flash.feeds.added", totals["created"]),
    )


@router.post("/feeds/{feed_id}/delete")
def delete_feed(feed_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    feed = access.feed(request, feed_id)
    if not feed:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_calendar"))
    db.execute("DELETE FROM ical_feed WHERE id = ?", (feed_id,))
    return _back(
        f"/apartments/{feed['apartment_id']}?view=bookings#calendars",
        msg=_flash(request, "flash.feeds.removed"),
    )


@router.post("/sync")
async def sync_now(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, "/")
    owner_user_id = access.owner_id(request)
    totals = await run_in_threadpool(icalsync.sync_all, owner_user_id=owner_user_id)
    # The deadline watch scans every active stay and decodes signatures, so it
    # belongs off the event loop with the sync above: on the single uvicorn
    # worker a synchronous scan stalls /healthz and every guest save.
    await run_in_threadpool(reporting.check_deadlines, owner_user_id=owner_user_id)
    return _back(
        return_to,
        msg=(
            _flash_plural(
                request,
                "flash.feeds.synced",
                totals["feeds"],
                created=totals["created"],
                updated=totals["updated"],
                cancelled=totals["cancelled"],
            )
        ),
        err=_flash(request, "flash.error.feeds_unreadable") if totals["errors"] else "",
    )


@router.post("/apartments/{apartment_id}/test-connection")
async def test_connection(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, f"/apartments/{apartment_id}")
    # A host pastes the credentials from the police letter and clicks the test.
    # Testing the saved values while the typed ones sat in the form was a
    # silent data loss, so the typed values are saved first and then tested.
    # 1085: the login saved before this post, for the lockout guard below.
    letter_listed, _letter_unticked = police_letter.confirmed_fields(form)
    before = access.apartment(request, apartment_id)
    login_before = ((before["uby_ws_user"] if before else "") or "").strip().lower()
    saved_now = False
    if _posted_credentials(form):
        rejected, _address_mismatch = _save_apartment_form(apartment_id, request, form)
        if rejected:
            return rejected
        saved_now = True
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    if (
        saved_now
        and "uby_ws_user" in letter_listed
        and not _form_str(form, "uby_ws_password")
        and _form_str(form, "uby_ws_user").lower() != login_before
    ):
        # 1085: a new login from the letter with the old stored password is not
        # tested: repeated refusals could lock the police account.
        return _back(
            return_to, msg=_flash(request, "flash.apartments.letter_new_login_no_password")
        )
    outcome = await _run_connection_test(request, apartment_id, apartment)
    if outcome != "ok":
        return _back(return_to, err=_flash(request, "flash.error.connection_failed"))
    property_setup.mark_tested(apartment_id)
    from .onboarding_wizard import wizard_setup_prefix

    if return_to.startswith(wizard_setup_prefix(apartment_id)) and _form_str(form, "setup_step") == "police":
        property_setup.mark_tested_in_wizard(apartment_id)
        stored = property_setup.load(apartment_id)
        nxt = "done" if stored and stored["finished"] else (
            property_setup.next_applicable_step("police", apartment, lock_available=False) or "done"
        )
        advanced = _setup_after_save(
            request,
            apartment_id,
            form,
            property_setup.wizard_url(apartment_id, nxt),
            saved_message=_flash(request, "flash.apartments.connection_ok"),
        )
        if advanced is not None:
            return advanced
    return _back(return_to, msg=_flash(request, "flash.apartments.connection_ok"))


async def _run_connection_test(request: Request, apartment_id: int, apartment) -> str:
    """The read-only connection test: "ok", "auth" or "unreachable".

    Sends only TestDostupnosti, MaximalniDelkaSeznamu and DejMiCiselnik.
    """
    client = reporting.client_for(apartment)
    try:
        available = await run_in_threadpool(client.test_availability)
        limit = await run_in_threadpool(client.max_batch_size)
    except UbyportAuthError as exc:
        db.audit(
            "ubyport_connection_failed",
            f"apartment={apartment_id} endpoint={client.endpoint} error={exc}",
        )
        return "auth"
    except (UbyportTransportError, UbyportError) as exc:
        db.audit(
            "ubyport_connection_failed",
            f"apartment={apartment_id} endpoint={client.endpoint} error={exc}",
        )
        return "unreachable"
    # The endpoint and the batch size are developer detail: the host only needs
    # to know the login worked, so the numbers go to the activity log.
    db.audit(
        "ubyport_connection_ok",
        f"apartment={apartment_id} endpoint={client.endpoint} "
        f"available={available} max_batch={limit}",
    )
    # 0414: a passed test is the verified UbyPort connection that starts the trial.
    from .. import billing_trial

    billing_trial.mark_verified(apartment_id, apartment["owner_user_id"])
    alerts.resolve(f"ubyport_auth_failed:{apartment_id}")
    # The error code book carries the severity that decides accepted or not
    # (police letter of 24 September 2026). Load it while the login is known
    # to work, so no host has to find "Refresh code lists" first. Best effort:
    # the connection test has already passed.
    try:
        rows = await run_in_threadpool(client.code_list, codelists.WS_KINDS[codelists.KIND_ERRORS])
        if rows:
            codelists.store(codelists.KIND_ERRORS, rows)
    except Exception as exc:  # noqa: BLE001 - never fail a passed connection test
        db.audit("ubyport_codebook_refresh_failed", f"apartment={apartment_id} error={exc}")
    return "ok"


@router.post("/apartments/{apartment_id}/police-letter")
async def police_letter_read(apartment_id: int, request: Request):
    """1085/1100: read a pasted police letter and fill the boxes. Saves nothing.

    The text lives only in this request: it is not stored, logged, audited or
    echoed. Only the values read from it go back to the host, in this answer
    (1100: the password too, with no-store). ``Accept: application/json``
    answers JSON for the paste-fills-at-once script; else the HTML page.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    wants_json = "application/json" in (request.headers.get("accept") or "")
    lang = host_i18n.lang_from_request(request)
    form = await request.form()
    letter_text = form.get("letter_text")
    if not isinstance(letter_text, str):
        letter_text = ""
    extra: Dict[str, Any] = {"property_view": "settings", "settings_section": "reporting"}
    failed_name = ""
    status = "failed"
    boxes: Dict[str, Dict[str, str]] = {}
    filled: List[str] = []
    missing: List[str] = []
    warnings: List[str] = []
    try:
        result = police_letter.parse_letter(letter_text)
        if result.status == "ok":
            status = "ok"
            boxes = _letter_fill(result)
            filled = [name for name, box in boxes.items() if box["value"]]
            missing = [name for name, box in boxes.items() if not box["value"]]
            prefill = {name: boxes[name]["value"] for name in filled}
            extra["letter_read"] = True
            extra["letter_prefill"] = prefill
            extra["letter_fields_value"] = ",".join(
                name for name in police_letter.FIELDS if name in prefill
            )
            extra["letter_saved"] = {
                name: _letter_saved_now(apartment, name, value)
                for name, value in prefill.items()
                if name != "uby_ws_password"
            }
            extra["letter_message"] = _letter_message(lang, filled, missing)
            extra["letter_check"] = bool(filled)
            findings = police_check.findings_for(
                lang,
                apartment,
                prefill=prefill,
                letter=police_check.letter_values(result, letter_text),
            )
            extra["police_findings"] = findings
            warnings = [item["text"] for item in findings if item["code"] in ("letter_mismatch", "letter_address")]
        else:
            status = result.status if result.status in ("empty", "too_long") else "failed"
            extra["letter_status"] = status
    except Exception as exc:  # noqa: BLE001 - a traceback here would print the pasted text
        failed_name = type(exc).__name__
        del exc
    wizard = _form_str(form, "setup_step") == "police"
    del letter_text, form
    if failed_name:
        status, boxes, filled, missing, warnings = "failed", {}, [], [], []
        extra = {
            "property_view": "settings",
            "settings_section": "reporting",
            "letter_status": "failed",
        }
        db.audit("police_letter_failed", f"apartment={apartment_id} error={failed_name}")
    elif filled:
        db.audit("police_letter_read", f"apartment={apartment_id} filled={','.join(filled)}")
    if wants_json:
        if status == "ok":
            message = extra.get("letter_message", "")
        else:
            message = host_i18n.translate(lang, f"police_letter.{status}")
        response = JSONResponse(
            {
                "status": status,
                "fields": boxes,
                "filled": filled,
                "missing": missing,
                "message": message,
                "warnings": warnings,
            }
        )
    else:
        if wizard:
            from .onboarding_wizard import render_wizard

            response = render_wizard(request, apartment_id, "police", extra=extra, status_code=422)
        else:
            response = _render_property_detail(apartment_id, request, extra=extra, status_code=422)
    response.headers["Cache-Control"] = "no-store"
    return response


@router.post("/apartments/{apartment_id}/refresh-codelists")
async def refresh_codelists(apartment_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, f"/apartments/{apartment_id}")
    apartment = access.apartment(request, apartment_id)
    if not apartment:
        return _back("/apartments", err=_flash(request, "flash.error.no_such_apartment"))
    try:
        c = reporting.client_for(apartment)
        written = await run_in_threadpool(codelists.refresh_all, c)
    except (UbyportTransportError, UbyportError):
        return _back(return_to, err=_flash(request, "flash.error.codelists_refresh"))
    return _back(
        return_to,
        msg=(
            _flash(
                request,
                "flash.apartments.codelists_refreshed",
                countries=written.get("staty", 0),
                purposes=written.get("ucely", 0),
                errors=written.get("chyby", 0),
            )
        ),
    )


# --- reservations --------------------------------------------------------

RESERVATION_PAGE_SIZE = 5

# Presets are what a host actually asks for; the two date boxes cover the rest.
RESERVATION_RANGES = ("upcoming", "current", "past", "all")


def _overdue_unfinished_ids(request: Request) -> List[int]:
    """Stays past their deadline that are not reported, the dashboard's own rule."""
    rows = reporting.dashboard_rows(owner_user_id=access.owner_id(request))
    return [
        int(row["reservation"]["id"])
        for row in rows
        if row["urgency"] == "overdue"
        and row["progress"]["status"] not in reporting.FINISHED_STATUSES
    ]


@router.get("/reservations")
def reservations_list(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    status = request.query_params.get("status", "active")
    if status not in ("active", "cancelled", "ignored", "all"):
        status = "active"
    apartment_id = _query_int(request, "apartment")
    date_from = _query_date(request, "from")
    date_to = _query_date(request, "to")

    # Prague civil date — matches deadlines.urgency and the host's calendar day.
    # UTC date.today() on the server lags Czech local time near midnight.
    today = deadlines.local_now().date().isoformat()
    date_range = request.query_params.get("range", "")
    archive_scope = request.query_params.get("archive_scope") == "1"
    show_archive = date_range == "archive" or archive_scope
    if date_range not in RESERVATION_RANGES and date_range != "archive":
        # Explicit dates win; with no range the host sees what is coming and who is in now (owner 2026-10-22).
        date_range = "custom" if (date_from or date_to or (archive_scope and date_range == "custom")) else "upcoming"
    if date_range == "upcoming":
        date_from, date_to = today, ""
    elif date_range == "past":
        # Departed stays only — a guest checking in today still belongs under Upcoming.
        date_from, date_to = "", (deadlines.local_now().date() - timedelta(days=1)).isoformat()
    elif date_range == "current":
        # In the flat today: arrived on or before today and leaving on or after it.
        date_from = date_to = today
    elif date_range == "all" or date_range == "archive":
        date_from = date_to = ""

    sql = (
        "SELECT r.*, a.internal_name, a.permalink_token, a.automation_mode, a.submit_after_hours, "
        "  (SELECT s.slug FROM apartment_slug s "
        "   WHERE s.apartment_id = a.id AND s.is_current = 1) AS permalink_slug "
        "FROM reservation r JOIN apartment a ON a.id = r.apartment_id "
        f"WHERE {db.null_safe_eq('a.owner_user_id')}"
    )
    params: List[Any] = [access.owner_id(request)]
    if show_archive:
        sql += " AND r.archived_at IS NOT NULL"
    else:
        sql += " AND r.archived_at IS NULL"
    if status != "all":
        sql += " AND r.status = ?"
        params.append(status)
    if apartment_id:
        sql += " AND a.id = ?"
        params.append(apartment_id)
    # A stay counts as inside the window when it overlaps it, so a guest who is
    # in the flat right now still shows under "upcoming".
    overdue_ids: list = []
    if date_from and date_range == "upcoming":
        # WP33: a stay whose police deadline has passed with a guest still
        # unfiled stays in the default view until it is filed, however long
        # ago the guests left. Hiding it is how a host misses a fine.
        overdue_ids = _overdue_unfinished_ids(request)
        if overdue_ids:
            marks = ",".join("?" for _ in overdue_ids)
            sql += f" AND (r.date_to >= ? OR r.id IN ({marks}))"
            params.extend([date_from, *overdue_ids])
        else:
            sql += " AND r.date_to >= ?"
            params.append(date_from)
    elif date_from:
        sql += " AND r.date_to >= ?"
        params.append(date_from)
    if date_to:
        if date_range == "past":
            sql += " AND r.date_to <= ?"
        else:
            sql += " AND r.date_from <= ?"
        params.append(date_to)
    report = request.query_params.get("report", "")
    if report == "failed":
        # Stays with a guest whose police report was refused or blocked.
        sql += (" AND EXISTS (SELECT 1 FROM guest g WHERE g.reservation_id = r.id"
                " AND g.submit_state IN ('error', 'blocked'))")
    total = int(db.query_one(f"SELECT COUNT(*) AS n FROM ({sql})", params)["n"])
    page_count = max(1, (total + RESERVATION_PAGE_SIZE - 1) // RESERVATION_PAGE_SIZE)
    page = max(1, min(_query_int(request, "page") or 1, page_count))
    offset = (page - 1) * RESERVATION_PAGE_SIZE
    # 1100: overdue unfiled stays first, then in house (leaving soonest), then upcoming (arriving soonest), then past (latest first).
    group = (
        "CASE WHEN r.date_from <= ? AND r.date_to >= ? THEN 0 "
        "WHEN r.date_from > ? THEN 1 ELSE 2 END"
    )
    overdue_first = ""
    overdue_params: list = []
    if overdue_ids:
        overdue_marks = ",".join("?" for _ in overdue_ids)
        overdue_first = f"CASE WHEN r.id IN ({overdue_marks}) THEN 0 ELSE 1 END, "
        overdue_params = list(overdue_ids)
    sql += (
        f" ORDER BY {overdue_first}{group},"
        f" CASE WHEN {group} = 0 THEN r.date_to WHEN {group} = 1 THEN r.date_from END ASC,"
        f" CASE WHEN {group} = 2 THEN r.date_to END DESC,"
        " r.date_from ASC, r.id ASC LIMIT ? OFFSET ?"
    )
    reservations = db.query(
        sql, [*params, *overdue_params, *([today] * 12), RESERVATION_PAGE_SIZE, offset]
    )
    rows = []
    # One guest query for the page, and each property read once, instead of
    # both again for every stay on it.
    preloaded = reporting.preload_guests(reservations)
    apartments_by_id: Dict[int, Any] = {}
    for row in reservations:
        if row["apartment_id"] not in apartments_by_id:
            apartments_by_id[row["apartment_id"]] = access.apartment(request, row["apartment_id"])
        apartment = apartments_by_id[row["apartment_id"]]
        progress = reporting.reservation_progress(row, preloaded.get(row["id"]))
        rows.append(
            {
                "reservation": row,
                "progress": progress,
                "controls": reporting.send_controls(row, apartment, progress) if apartment else {},
                # The bulk action only reaches stays in a live apartment, so the
                # count has to ignore the rest even though their row is listed.
                "apartment_active": bool(apartment and apartment["active"]),
            }
        )
    ready_send_count = sum(
        1 for item in rows if item["controls"].get("send_enabled") and item["apartment_active"]
    )
    # 0137: "Send all ready" is the manual-sending control; a host whose properties all send
    # automatically never sees it. Archived properties count: their stays still list.
    manual_send = db.query_one(
        "SELECT 1 AS x FROM apartment WHERE owner_user_id = ? AND automation_mode = 'manual' LIMIT 1",
        (access.owner_id(request),),
    ) is not None
    query_params = [(key, value) for key, value in request.query_params.multi_items() if key != "page"]

    def page_url(number: int) -> str:
        return "/reservations?" + urlencode([*query_params, ("page", number)])

    return _with_calendar_refresh(request, render(
        request,
        "reservations.html",
        {
            "rows": rows,
            "ready_send_count": ready_send_count,
            "manual_send": manual_send,
            "status": status,
            "report": report,
            "apartments": access.apartments(request, "id, internal_name"),
            "apartment_id": apartment_id,
            "date_from": date_from,
            "date_to": date_to,
            "date_range": date_range,
            "total": total,
            "page": page,
            "page_count": page_count,
            "page_size": RESERVATION_PAGE_SIZE,
            "previous_page_url": page_url(page - 1) if page > 1 else "",
            "next_page_url": page_url(page + 1) if page < page_count else "",
            "has_any": bool(db.query_one(
                "SELECT 1 AS x FROM reservation r JOIN apartment a ON a.id = r.apartment_id "
                f"WHERE {db.null_safe_eq('a.owner_user_id')} LIMIT 1",
                (access.owner_id(request),),
            )),
            # Without a feed there is nothing to sync, so an empty list offers
            # "connect a calendar" rather than sending the host to the properties.
            "feed_count": int(
                db.query_one(
                    "SELECT COUNT(*) AS n FROM ical_feed f "
                    "JOIN apartment a ON a.id = f.apartment_id "
                    f"WHERE {db.null_safe_eq('a.owner_user_id')} AND a.archived_at IS NULL AND f.active = 1",
                    (access.owner_id(request),),
                )["n"]
            ),
            "return_to": request.url.path
            + (f"?{request.url.query}" if request.url.query else ""),
            "show_archive": show_archive,
        },
    ))


@router.post("/reservations")
async def reservation_create(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    apartment_id = _form_int(form, "apartment_id")
    date_from = _form_str(form, "date_from")
    date_to = _form_str(form, "date_to")
    calendar_json = _form_str(form, "calendar") == "1" and "application/json" in request.headers.get("accept", "")
    if calendar_json:
        errors = {}
        try:
            dashboard_calendar.parse_dates(date_from, date_to)
        except (ValueError, TypeError):
            errors["date_to"] = _flash(request, "flash.error.dates_order")
        apartment = access.apartment(request, apartment_id) if apartment_id else None
        if not apartment or not apartment["active"] or apartment["archived_at"]:
            errors["apartment_id"] = _flash(request, "flash.error.no_such_apartment")
        guest_value = _form_str(form, "expected_guests")
        if guest_value and (_form_int(form, "expected_guests") is None or not 1 <= _form_int(form, "expected_guests") <= 60):
            errors["expected_guests"] = _flash(request, "calendar.guests_error")
        if errors:
            return JSONResponse({"errors": errors}, status_code=422, headers={"Cache-Control": "no-store"})
        if _form_str(form, "allow_overlap") != "1" and dashboard_calendar.overlapping_count(apartment_id, date_from, date_to):
            return JSONResponse(
                {"error": _flash(request, "calendar.overlap"), "overlap": True},
                status_code=409, headers={"Cache-Control": "no-store"},
            )
    if not (apartment_id and date_from and date_to):
        return _back("/reservations", err=_flash(request, "flash.error.stay_dates_required"))
    if not access.apartment(request, apartment_id):
        return _back("/reservations", err=_flash(request, "flash.error.no_such_apartment"))
    if date_to <= date_from:
        return _back("/reservations", err=_flash(request, "flash.error.dates_order"))
    reservation_id = db.insert(
        "reservation",
        {
            "apartment_id": apartment_id,
            "source": "manual",
            # A manual stay has no iCal uid to inherit. The old
            # f"manual-{db.utcnow()}-{date_from}" had one-second resolution, so a
            # double-click on "Create stay" hit the UNIQUE index and the second
            # request died with a 500 after the first had already created it.
            "uid": f"manual-{secrets.token_hex(8)}",
            "date_from": date_from,
            "date_to": date_to,
            "summary": _form_str(form, "summary") or None,
            "expected_guests_override": _form_int(form, "expected_guests"),
            "guest_email": _form_str(form, "guest_email"),
            "host_note": _form_str(form, "host_note"),
            "status": "active",
            "created_at": db.utcnow(),
            "updated_at": db.utcnow(),
        },
    )
    # 0883: the claim mail goes out only on the full Create form, only to a valid
    # guest e-mail, and only when the host typed the guest count. That count is
    # the declared party size. A blank count would store 1 guest and the guest
    # would never be asked, so UbyPort would under-report. The calendar
    # quick-create never sends. A failed send never breaks stay creation.
    guest_addr = mail.normalise_email(_form_str(form, "guest_email"))
    party_size = _form_int(form, "expected_guests")
    if not calendar_json and guest_addr and party_size is not None and party_size >= 1 and mail.mail_enabled():
        reservation = access.reservation(request, reservation_id)
        apartment = access.apartment(request, apartment_id)
        if reservation and apartment:
            try:
                ok, _err, _secret = await run_in_threadpool(
                    lambda: claim.start_claim(
                        reservation,
                        apartment,
                        email=guest_addr,
                        party_size=party_size,
                        # The guest's language is not known at this point, so
                        # the mail is English.
                        lang="en",
                    )
                )
            except Exception:
                log.exception("claim mail on stay create failed, reservation=%s", reservation_id)
                ok = False
            if ok:
                db.audit("guest_link_sent_on_create", f"reservation={reservation_id}")
    if calendar_json:
        return JSONResponse(
            {"id": reservation_id, "url": f"/reservations/{reservation_id}?return_to=/"},
            status_code=201, headers={"Cache-Control": "no-store"},
        )
    return _back(f"/reservations/{reservation_id}", msg=_flash(request, "flash.reservations.created"))


# --- exports -------------------------------------------------------------
# /reservations.csv and /submissions/receipts.zip are literal siblings of the
# int-typed /reservations/{id} and /submissions/{id} routes, so the export
# router has to be included before those are declared.
router.include_router(exports.router)
router.include_router(privacy_requests.router)


# A transport_error result names its cause (A1). The flash is chosen by that
# field, never by matching the error text. outcome_unknown never comes here.
_TRANSPORT_FLASH = {
    "dial": "flash.error.ubyport_unreachable",
    "auth": "flash.error.ubyport_login_refused",
    "fault": "flash.error.ubyport_fault",
    "http4xx": "flash.error.ubyport_http_error",
    "redirect": "flash.error.ubyport_http_error",
}


def _transport_flash(request, result) -> str:
    key = _TRANSPORT_FLASH.get(result.get("cause") or "", "flash.error.ubyport_send_failed")
    if key == "flash.error.ubyport_fault":
        from ..ubyport import faults

        detail = result.get("detail") or ""
        row_key = faults.matched_text_key("fault", detail)
        if row_key:
            return _flash(request, row_key)
        return _flash(request, key, detail=faults.host_detail(detail))
    if key == "flash.error.ubyport_http_error":
        return _flash(request, key, detail=result.get("detail") or "")
    return _flash(request, key)


@router.post("/reservations/submit-ready")
async def reservations_submit_ready(request: Request):
    """Send every stay that is ready and allowed to go out now."""
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = security.safe_local_path(_form_str(form, "return_to"), "/reservations")
    reservations = db.query(
        "SELECT r.* FROM reservation r JOIN apartment a ON a.id = r.apartment_id "
        "WHERE r.status = 'active' AND r.archived_at IS NULL AND a.active = 1 "
        f"AND a.archived_at IS NULL AND {db.null_safe_eq('a.owner_user_id')}",
        (access.owner_id(request),),
    )
    sent_stays = 0
    sent_guests = 0
    failed_result = None
    for reservation in reservations:
        apartment = access.apartment_for_reservation(reservation, access.owner_id(request))
        if not apartment:
            continue
        progress = reporting.reservation_progress(reservation)
        if not reporting.send_controls(reservation, apartment, progress)["send_enabled"]:
            continue
        guest_ids = [guest["id"] for guest in progress["reportable"] if guest["submit_state"] != reporting.SENT]
        if not guest_ids:
            continue
        results = await run_in_threadpool(
            reporting.submit_for_apartment,
            reservation["apartment_id"],
            only_guest_ids=guest_ids,
            mode="manual_bulk",
            ignore_automation=True,
        )
        if not results:
            continue
        batch_sent = sum(r.get("submitted", 0) for r in results)
        if failed_result is None:
            failed_result = next(
                (r for r in results if r.get("state") == "transport_error"), None
            )
        if batch_sent:
            sent_stays += 1
            sent_guests += batch_sent
    if not sent_guests:
        if failed_result is not None:
            return _back(return_to, err=_transport_flash(request, failed_result))
        return _back(
            return_to,
            err=_flash(request, "flash.error.nothing_ready"),
        )
    return _back(
        return_to,
        msg=_flash_plural(
            request,
            "flash.reservations.sent",
            sent_guests,
            guests=sent_guests,
            stays=_plural_param(request, "flash.reservations.sent.stays", sent_stays),
        ),
    )


@router.get("/reservations/{reservation_id}")
def reservation_detail(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(
        request,
        reservation_id,
        "r.*, a.internal_name, a.permalink_token, a.automation_mode, a.submit_after_hours",
    )
    if not reservation:
        raise HTTPException(status_code=404)
    progress = reporting.reservation_progress(reservation)
    apartment = access.apartment(request, reservation["apartment_id"])
    send_controls = reporting.send_controls(reservation, apartment, progress) if apartment else {}
    guest_rows = []
    for guest in progress["guests"]:
        guest_rows.append(
            {
                "guest": guest,
                "issues": reporting.guest_issues(guest, reservation),
                "complete": reporting.guest_is_complete(guest, reservation),
                "verified": reporting.guest_identity_verified(guest),
                "has_passport_photo": reporting.guest_has_passport_photo(guest),
                "needs_verification": (
                    validation.guest_is_reportable(guest["nationality"])
                    and not reporting.guest_identity_verified(guest)
                ),
            }
        )
    check_in = reporting.reservation_deadline_anchor(reservation)
    submissions = db.query(
        # The stay's report list renders four columns; the envelope and the
        # stored receipts are the bulk of the row and neither is shown.
        "SELECT id, created_at, state, pseudo_stamp, "
        "       (receipt_pdf IS NOT NULL AND TRIM(receipt_pdf) != '') AS has_receipt "
        "FROM submission WHERE id IN ("
        "  SELECT DISTINCT submission_id FROM guest WHERE reservation_id = ? AND submission_id IS NOT NULL"
        # A duplicate answer moves submission_id to the refused resend; the
        # report that holds the Doručenka is kept in receipt_submission_id.
        "  UNION SELECT DISTINCT receipt_submission_id FROM guest"
        "  WHERE reservation_id = ? AND receipt_submission_id IS NOT NULL"
        ") AND apartment_id = ? ORDER BY created_at DESC",
        (reservation_id, reservation_id, reservation["apartment_id"]),
    )
    stay_claim = claim.ensure_row(reservation_id)
    return render(
        request,
        "reservation_detail.html",
        {
            "reservation": reservation,
            "progress": progress,
            "send_controls": send_controls,
            "guest_rows": guest_rows,
            "check_in": check_in,
            "deadline": deadlines.reporting_deadline(check_in) if check_in else None,
            "submissions": submissions,
            "return_to": _safe_return_to(request, "/reservations"),
            "guest_link": (
                f"{config.PUBLIC_BASE_URL}/l/"
                f"{guest_slug.link_key(apartment) if apartment else reservation['permalink_token']}"
                f"/{reservation_id}"
            ),
            "stay_claim": stay_claim,
            "claim_resend": {
                "enabled": bool(
                    mail.mail_enabled()
                    and not demo.is_demo_stay(reservation)
                    and stay_claim["state"] == claim.CLAIMED
                    and not stay_claim["guest_access_locked_at"]
                ),
            },
            "is_demo_stay": demo.is_demo_stay(reservation),
            "hand_filing": (
                {"count": 0, "candidates": 0}
                if demo.is_demo_stay(reservation)
                else reporting.hand_filing_view(progress)
            ),
            "stay_invoice": invoices.active_invoice_for_stay(reservation_id),
            "door_code": (
                door_codes.view(reservation, apartment)
                if apartment
                else None
            ),
        },
    )


def _keep_or_clear_lead_reduction(reservation, payload: Dict[str, Any]) -> None:
    """1095: a host count edit on a stay the lead reduced.

    Re-saving the number shown keeps the reduction (the override is not
    written); any other number is the host's decision and clears it.
    """
    try:
        reduced = reservation["lead_reduced_guests"]
    except (KeyError, IndexError):
        reduced = None
    if not reduced:
        return
    if payload["expected_guests_override"] == reporting.expected_guest_count(reservation):
        del payload["expected_guests_override"]
        return
    payload["lead_reduced_guests"] = None
    payload["lead_reduced_from"] = None
    payload["lead_reduced_at"] = None


@router.post("/reservations/{reservation_id}")
async def reservation_update(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    form = await request.form()
    payload: Dict[str, Any] = {
        "guest_email": _form_str(form, "guest_email"),
        "host_note": _form_str(form, "host_note"),
        "updated_at": db.utcnow(),
    }
    if "summary" in form:
        payload["summary"] = _form_str(form, "summary")[:160]
    if "expected_guests_override" in form:
        expected = _form_int(form, "expected_guests_override")
        if expected is not None and not 1 <= expected <= 60:
            return JSONResponse({"ok": False}, status_code=422)
        payload["expected_guests_override"] = expected
        _keep_or_clear_lead_reduction(reservation, payload)
    status = _form_str(form, "status")
    if status in ("active", "cancelled", "ignored"):
        payload["status"] = status
    db.update("reservation", reservation_id, payload)
    if payload.get("status") in ("cancelled", "ignored"):
        row = db.query_one("SELECT * FROM reservation WHERE id = ?", (reservation_id,))
        if row:
            claim.expire_on_cancel(row)
    else:
        if payload.get("status") == "active":
            alerts.resolve(f"cancelled_with_guests:{reservation_id}")
        current = db.query_one(
            "SELECT apartment_id FROM reservation WHERE id = ?", (reservation_id,)
        )
        if current:
            await run_in_threadpool(
                reporting.submit_stay_if_complete,
                current["apartment_id"],
                reservation_id,
            )
    return _back(
        f"/reservations/{reservation_id}", msg=_flash(request, "flash.reservations.saved")
    )


@router.post("/reservations/{reservation_id}/remove-empty-slot")
async def reservation_remove_empty_slot(reservation_id: int, request: Request):
    """Correct a mistaken headcount, never delete a guest record.

    The atomic predicate also rejects a stale tab or a guest who registered
    between rendering the page and pressing Remove. Double clicks are safe.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return JSONResponse({"ok": False}, status_code=404)
    form = await request.form()
    expected = _form_int(form, "expected")
    back = f"/reservations/{reservation_id}#guests"
    if expected is None or not 2 <= expected <= 60:
        return _back(back, err=_flash(request, "host.count_changed"))
    changed = db.execute_rowcount(
        "UPDATE reservation SET expected_guests_override = ?, updated_at = ?, "
        "lead_reduced_guests = NULL, lead_reduced_from = NULL, lead_reduced_at = NULL "
        "WHERE id = ? AND status = 'active' AND archived_at IS NULL "
        "AND CASE WHEN lead_reduced_guests IS NOT NULL AND lead_reduced_guests > 0 "
        "AND lead_reduced_guests < COALESCE(NULLIF(expected_guests_override, 0), declared_guests) "
        "THEN lead_reduced_guests ELSE COALESCE(NULLIF(expected_guests_override, 0), declared_guests) END = ? "
        "AND (SELECT COUNT(*) FROM guest WHERE reservation_id = reservation.id "
        "AND archived_at IS NULL) < ? "
        f"AND apartment_id IN (SELECT id FROM apartment WHERE {db.null_safe_eq('owner_user_id')})",
        (expected - 1, db.utcnow(), reservation_id, expected, expected, access.owner_id(request)),
    )
    if not changed:
        return _back(back, err=_flash(request, "host.count_changed"))
    db.audit("reservation_headcount_corrected", f"id={reservation_id} expected={expected - 1}")
    await run_in_threadpool(reporting.submit_stay_if_complete, reservation["apartment_id"], reservation_id)
    if config.HEADCOUNT_LEAD_LIVE:
        # 1095 (owner Q7): a lower count can complete the stay, so the door code
        # and the bill follow the submit, in the order of the guest save.
        await run_in_threadpool(door_codes.on_registration_complete, reservation_id)
        fresh = db.query_one("SELECT * FROM reservation WHERE id = ?", (reservation_id,))
        apartment = db.query_one(
            "SELECT * FROM apartment WHERE id = ?", (reservation["apartment_id"],)
        )
        if fresh and apartment:
            await run_in_threadpool(claim.maybe_notify_completion, fresh, apartment)
    return _back(back, msg=_flash(request, "flash.reservations.saved"))


@router.post("/reservations/{reservation_id}/quick-edit")
async def reservation_quick_edit(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return JSONResponse({"ok": False}, status_code=404)
    form = await request.form()
    payload: Dict[str, Any] = {"updated_at": db.utcnow()}
    if "summary" in form:
        payload["summary"] = _form_str(form, "summary")[:160]
    if "expected_guests_override" in form:
        expected = _form_int(form, "expected_guests_override")
        if expected is not None and not 1 <= expected <= 60:
            return JSONResponse({"ok": False}, status_code=422)
        payload["expected_guests_override"] = expected
        _keep_or_clear_lead_reduction(reservation, payload)
    db.update("reservation", reservation_id, payload)
    await run_in_threadpool(
        reporting.submit_stay_if_complete,
        reservation["apartment_id"],
        reservation_id,
    )
    if request.headers.get("X-Requested-With") == "fetch":
        return JSONResponse({"ok": True})
    return _back(
        f"/reservations/{reservation_id}", msg=_flash(request, "flash.reservations.saved")
    )


@router.post("/reservations/{reservation_id}/delete-demo")
async def reservation_delete_demo(reservation_id: int, request: Request):
    """0100: delete the setup guide's demo stay. A real stay is never deleted here."""
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation or not demo.is_demo_stay(reservation):
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    demo.delete_demo_stay(reservation_id, reservation["apartment_id"])
    db.audit("demo_stay_deleted", f"id={reservation_id}")
    return _back("/reservations", msg=_flash(request, "flash.setup.demo_deleted"))


@router.post("/reservations/{reservation_id}/archive")
async def reservation_archive(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    if reservation["archived_at"]:
        return _back(f"/reservations/{reservation_id}", err=_flash(request, "flash.error.already_archived"))
    form = await request.form()
    return_to = _form_return_to(form, _redirect_path_from_referer(request, "/reservations"))
    db.update("reservation", reservation_id, {"archived_at": db.utcnow(), "updated_at": db.utcnow()})
    db.audit("reservation_archived", f"id={reservation_id}")
    return _back(
        _with_undo(return_to, reservation_id),
        msg=_flash(request, "archive.stay_moved"),
    )


@router.post("/reservations/{reservation_id}/unarchive")
async def reservation_unarchive(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, f"/reservations/{reservation_id}")
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    if not reservation["archived_at"]:
        return _back(return_to, err=_flash(request, "flash.error.not_archived"))
    db.update("reservation", reservation_id, {"archived_at": None, "updated_at": db.utcnow()})
    db.audit("reservation_unarchived", f"id={reservation_id}")
    return _back(return_to, msg=_flash(request, "flash.reservations.restored"))


@router.post("/reservations/{reservation_id}/reopen-guest")
async def reservation_reopen_guest(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    claim.reopen_guest_access(reservation_id)
    db.audit("guest_access_reopened", f"reservation={reservation_id}")
    return _back(f"/reservations/{reservation_id}", msg=_flash(request, "flash.reservations.access_reopened"))


# The resend errors that have their own copy; any other code from start_claim
# gets the generic line, so the host never sees a raw key.
CLAIM_RESEND_ERRORS = {
    "not_claimed": "flash.error.claim_resend_not_claimed",
    "locked": "flash.error.claim_resend_locked",
    "cooldown": "flash.error.claim_resend_cooldown",
    "recipient_rate": "flash.error.claim_resend_recipient_rate",
}
CLAIM_RESEND_FAILED = "flash.error.claim_resend_failed"


@router.post("/reservations/{reservation_id}/resend-claim")
async def reservation_resend_claim(reservation_id: int, request: Request):
    """Re-send the guest form link to the stay's one verified e-mail."""
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    back = f"/reservations/{reservation_id}"
    if not mail.mail_enabled():
        return _back(back, err=_flash(request, "flash.error.claim_resend_mail_off"))
    if demo.is_demo_stay(reservation):
        return _back(back, err=_flash(request, CLAIM_RESEND_FAILED))
    apartment = access.apartment(request, reservation["apartment_id"])
    if not apartment:
        return _back(back, err=_flash(request, "flash.error.no_such_stay"))
    ok, err = await run_in_threadpool(
        lambda: claim.resend_to_verified_email(reservation, apartment)
    )
    if not ok:
        return _back(back, err=_flash(request, CLAIM_RESEND_ERRORS.get(err, CLAIM_RESEND_FAILED)))
    # No guest data in the audit row: the stay id is enough to find the mail.
    db.audit("guest_claim_resent", f"reservation={reservation_id}")
    return _back(back, msg=_flash(request, "flash.reservations.claim_resent"))


@router.post("/reservations/{reservation_id}/release-claim")
async def reservation_release_claim(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    claim.release(reservation_id)
    db.audit("guest_claim_released", f"reservation={reservation_id}")
    return _back(f"/reservations/{reservation_id}", msg=_flash(request, "flash.reservations.claim_released"))


@router.post("/reservations/{reservation_id}/filed-by-hand")
async def reservation_filed_by_hand(reservation_id: int, request: Request):
    """WP23: the host filed this stay in the UbyPort web application."""
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    back = f"/reservations/{reservation_id}#reports"
    if demo.is_demo_stay(reservation):
        # 0100: a demo stay is not reported at all, by UbyHost or by hand.
        return _back(back, err=_flash(request, "hint.demo_stay"))
    form = await request.form()
    filed_at = reporting.parse_manual_filed_at(_form_str(form, "filed_at") or "")
    if not filed_at:
        return _back(back, err=_flash(request, "flash.error.hand_filing_time"))
    reference = reporting.clean_manual_reference(_form_str(form, "reference"))
    result = reporting.mark_filed_by_hand(reservation_id, filed_at, reference)
    if not result["marked"]:
        key = "flash.error.hand_filing_busy" if result["busy"] else "flash.error.hand_filing_nothing"
        return _back(back, err=_flash(request, key))
    # No guest data in the audit row: ids, counts and the host's own reference.
    db.audit(
        "stay_filed_manually",
        f"reservation={reservation_id} guests={result['marked']} filed_at={filed_at}"
        + (f" busy={result['busy']}" if result["busy"] else "")
        + (f" reference={reference}" if reference else ""),
    )
    return _back(back, msg=_flash(request, "flash.hand_filing.marked"))


@router.post("/reservations/{reservation_id}/filed-by-hand/undo")
async def reservation_filed_by_hand_undo(reservation_id: int, request: Request):
    """WP23: take back a "filed by hand" mark made by mistake, within 24 hours."""
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    back = f"/reservations/{reservation_id}#reports"
    undone = reporting.undo_filed_by_hand(reservation_id)
    if not undone:
        return _back(back, err=_flash(request, "flash.error.hand_filing_undo_closed"))
    db.audit("stay_filed_manually_undone", f"reservation={reservation_id} guests={len(undone)}")
    return _back(back, msg=_flash(request, "flash.hand_filing.undone"))


@router.post("/reservations/{reservation_id}/submit")
async def reservation_submit(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    apartment = access.apartment(request, reservation["apartment_id"])
    progress = reporting.reservation_progress(reservation)
    controls = reporting.send_controls(reservation, apartment, progress) if apartment else {}
    if not controls.get("send_enabled"):
        return _back(
            f"/reservations/{reservation_id}",
            err=_flash(
                request,
                controls.get("send_hint_key") or "flash.error.not_sendable",
            ),
        )
    form = await request.form()
    # Re-sending an accepted record creates a duplicate, which UbyPort counts
    # against the host and cannot be corrected. The single-guest resend route
    # gates this on an explicit tick; the whole-stay route must not be the
    # cheaper way around it, especially with no CSRF token to lean on.
    allow_resend = bool(form.get("allow_resend"))
    if allow_resend and not form.get("confirm_duplicate"):
        return _back(
            f"/reservations/{reservation_id}",
            err=_flash(request, "flash.error.confirm_duplicate_resend"),
        )
    return_to = security.safe_local_path(
        _form_str(form, "return_to"), f"/reservations/{reservation_id}"
    )
    guest_ids = [
        guest["id"]
        for guest in db.query("SELECT id FROM guest WHERE reservation_id = ?", (reservation_id,))
    ]
    results = await run_in_threadpool(
        reporting.submit_for_apartment,
        reservation["apartment_id"],
        only_guest_ids=guest_ids,
        mode="manual",
        ignore_automation=True,
        allow_resend=allow_resend,
    )
    if not results:
        return _back(
            return_to,
            err=_flash(request, "flash.error.nothing_sendable"),
        )
    first = results[0]
    if first.get("state") == "noop":
        return _back(
            return_to,
            err=_flash(request, first.get("error_key") or "flash.error.nothing_to_send"),
        )
    if first.get("state") == "not_configured":
        # The list of missing fields is on the property page, already in the
        # host's language; repeating it here in English would undo UX-35.
        return _back(return_to, err=_flash(request, "flash.error.ubyport_not_configured"))
    if first.get("state") == "outcome_unknown":
        db.audit(
            "ubyport_send_outcome_unknown",
            f"apartment={reservation['apartment_id']} error={first.get('error')}",
        )
        return _back(return_to, err=_flash(request, "flash.error.ubyport_outcome_unknown"))
    if first.get("state") == "transport_error":
        db.audit(
            "ubyport_send_failed",
            f"apartment={reservation['apartment_id']} error={first.get('error')}",
        )
        return _back(return_to, err=_transport_flash(request, first))
    sent = sum(r.get("submitted", 0) for r in results)
    failed = sum(r.get("failed", 0) + r.get("blocked", 0) for r in results)
    if failed:
        return _back(
            return_to,
            msg=_flash_plural(request, "flash.reservations.accepted", sent),
            err=_flash_plural(request, "flash.error.rejected", failed),
        )
    return _back(
        return_to, msg=_flash_plural(request, "flash.reservations.reported", sent)
    )


# --- guests --------------------------------------------------------------

def _guest_payload(form) -> Dict[str, Any]:
    payload: Dict[str, Any] = dict(_guest_form_payload(form))
    payload["stay_from"] = _form_str(form, "stay_from") or None
    payload["stay_to"] = _form_str(form, "stay_to") or None
    doc_type = _form_str(form, "doc_type")
    payload["doc_type"] = doc_type if doc_type in validation.DOC_TYPES else None
    return payload


def _guest_signature_from_form(form, existing=None) -> str:
    stored = existing["signature_png"] if existing else None
    return _kept_signature(_form_str(form, "signature"), stored)


def _signature_for_display(guest) -> str:
    """What the hidden signature field may post back, if anything.

    [F33]: a row can hold a value the save paths refuse (one filed before the
    validator existed, or a preview of a rejected submit). Handing it back would
    only re-submit it, so it is shown as blank - which means "keep what is
    stored".
    """
    value = (guest["signature_png"] or "") if guest else ""
    return value if validation.is_valid_signature(value) else ""


def _guest_edit_redirect(guest_id: int, reservation_id: int, return_to: str) -> str:
    base = f"/guests/{guest_id}"
    default = f"/reservations/{reservation_id}"
    if not return_to or return_to == default:
        return base
    return f"{base}?return_to={quote(return_to, safe='')}"


def _render_host_guest_form(
    request: Request,
    reservation,
    guest,
    issues,
    *,
    editing: bool,
    return_to: str = "",
):
    # A guest not yet saved has nothing stored to hide; what the form echoes
    # back is what the person at the keyboard just typed.
    identity_hidden = bool(
        editing and guest and guest["id"]
        and not access.identity_visible(request, int(guest["id"]))
    )
    return render(
        request,
        "guest_form_admin.html",
        {
            "return_to": security.safe_local_path(
                return_to or request.query_params.get("return_to"),
                f"/reservations/{reservation['id']}",
            ),
            "reservation": reservation,
            "guest": guest,
            "issues": issues,
            "editing": editing,
            "identity_hidden": identity_hidden,
            "signature_value": "" if identity_hidden else _signature_for_display(guest),
            "doc_types": validation.DOC_TYPES,
            "selected_doc_type": (
                stay_fee.doc_type_of(guest)
                if guest
                else stay_fee.default_doc_type(None)
            ),
            "countries": codelists.nationality_options("en"),
            "purposes": codelists.purpose_options("en"),
            "has_passport_photo": reporting.guest_has_passport_photo(guest) if guest else False,
            "passport_is_pdf": (
                passport_photos.is_pdf_attachment(int(guest["id"]))
                if guest and reporting.guest_has_passport_photo(guest)
                else False
            ),
            "needs_verification": (
                guest
                and validation.guest_is_reportable(guest["nationality"])
                and not reporting.guest_identity_verified(guest)
            ),
        },
    )


@router.get("/reservations/{reservation_id}/guests/new")
def guest_new(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(
        request, reservation_id, "r.*, a.default_purpose, a.internal_name"
    )
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    return _render_host_guest_form(request, reservation, None, [], editing=False)


@router.post("/reservations/{reservation_id}/guests")
async def guest_create(reservation_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    reservation = access.reservation(request, reservation_id)
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    form = await request.form()
    payload = _guest_payload(form)
    signature = _guest_signature_from_form(form)
    preview = {**payload, "signature_png": signature, "entered_by": "host"}
    return_to = _form_return_to(form, f"/reservations/{reservation_id}")
    issues = reporting.guest_issues(preview, reservation)
    if validation.errors_only(issues):
        return _render_host_guest_form(
            request,
            reservation,
            preview,
            issues,
            editing=False,
            return_to=return_to,
        )
    now = db.utcnow()
    is_first = not db.query_one("SELECT 1 AS x FROM guest WHERE reservation_id = ?", (reservation_id,))
    identity = {}
    if validation.guest_is_reportable(payload["nationality"]):
        identity = {
            "identity_verified_at": now,
            "identity_verified_by": access.owner_id(request),
        }
    payload.update(
        {
            "reservation_id": reservation_id,
            "is_lead": 1 if is_first else 0,
            "entered_by": "host",
            "signature_png": signature,
            "signed_at": now,
            "filled_at": now,
            "submit_state": (
                reporting.NOT_REQUIRED
                if not validation.guest_is_reportable(payload["nationality"])
                else reporting.PENDING
            ),
            "created_at": now,
            "updated_at": now,
            **identity,
        }
    )
    guest_id = db.insert("guest", payload)
    db.audit("guest_created", f"id={guest_id} reservation={reservation_id} by=host")
    await run_in_threadpool(
        reporting.submit_stay_if_complete,
        reservation["apartment_id"],
        reservation_id,
    )
    return _back(return_to, msg=_flash(request, "flash.guests.added"))


@router.get("/guests/{guest_id}")
def guest_edit(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        raise HTTPException(status_code=404)
    reservation = db.query_one(
        "SELECT r.*, a.default_purpose, a.internal_name FROM reservation r "
        "JOIN apartment a ON a.id = r.apartment_id WHERE r.id = ?",
        (guest["reservation_id"],),
    )
    return _render_host_guest_form(
        request,
        reservation,
        guest,
        reporting.guest_issues(guest, reservation),
        editing=True,
    )


@router.post("/guests/{guest_id}")
async def guest_update(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    form = await request.form()
    return_to = _form_return_to(form, f"/reservations/{guest['reservation_id']}")
    if guest["restricted_at"]:
        # BE-9: a restricted record is read-only until the restriction is lifted.
        return _back(
            return_to,
            err=_flash(request, "flash.error.guest_restricted"),
        )
    reservation = db.query_one(
        "SELECT r.*, a.default_purpose, a.internal_name FROM reservation r "
        "JOIN apartment a ON a.id = r.apartment_id WHERE r.id = ?",
        (guest["reservation_id"],),
    )
    payload = _guest_payload(form)
    signature = _guest_signature_from_form(form, guest)
    if not access.identity_visible(request, guest_id):
        # The form showed these masked and without inputs, so the stored values
        # stand: a masked number must never be saved over the real one.
        payload["doc_number"] = guest["doc_number"]
        payload["visa_number"] = guest["visa_number"]
        signature = guest["signature_png"] or ""
    if reporting.guest_is_filed(guest):
        # Filed (by UbyHost or by hand): the police hold this record and UbyPort
        # has no call that corrects it, so the reported fields and the signature
        # are read-only here. The form posts none of them (they render
        # disabled); a post that does carry them, from an old tab or by hand,
        # must match what was filed or nothing is saved.
        for field in reporting.FILED_FIELDS:
            if field not in form:
                payload[field] = guest[field]
        posted_signature = _form_str(form, "signature")
        signature_changed = bool(
            posted_signature
            and validation.is_valid_signature(posted_signature)
            and posted_signature != (guest["signature_png"] or "")
        )
        if signature_changed or reporting.filed_record_changed(
            guest, {**dict(guest), **payload}, reservation
        ):
            db.audit("guest_update_refused_filed", f"id={guest_id} by=host")
            return _back(_guest_edit_redirect(guest_id, guest["reservation_id"], return_to), err=_flash(request, "flash.error.guest_filed_locked"))
        # Only what never went to the police is saved.
        payload = {"doc_type": payload["doc_type"]}
        signature = guest["signature_png"] or ""
    preview = {**guest, **payload, "signature_png": signature, "entered_by": "host"}
    issues = reporting.guest_issues(preview, reservation)
    if validation.errors_only(issues) and not reporting.guest_is_filed(guest):
        return _render_host_guest_form(
            request,
            reservation,
            preview,
            issues,
            editing=True,
            return_to=return_to,
        )
    payload["signature_png"] = signature
    if reporting.guest_is_filed(guest):
        payload.pop("signature_png")
    elif signature.startswith("data:image/") and signature != (guest["signature_png"] or ""):
        payload["signed_at"] = db.utcnow()
    payload["updated_at"] = db.utcnow()
    if reporting.guest_is_filed(guest):
        # Changing the stay-fee document type attests nothing about identity.
        pass
    elif validation.guest_is_reportable(payload["nationality"]):
        payload["identity_verified_at"] = db.utcnow()
        payload["identity_verified_by"] = access.owner_id(request)
    if guest["submit_state"] == reporting.SENT:
        # Already filed: the record in the register is what it is. The host's
        # edit is saved, but the state (and so the proof pointer) is kept.
        pass
    elif not validation.guest_is_reportable(payload["nationality"]):
        payload["submit_state"] = reporting.NOT_REQUIRED
    elif reporting.edit_keeps_duplicate_block(guest, {**dict(guest), **payload}, reservation):
        # Brief 1121: the register refused this record as one it already holds,
        # and this edit changes nothing it reports. The state, the error text
        # and the retry count are kept; the other columns are saved.
        pass
    elif guest["submit_state"] in (reporting.ERROR, reporting.BLOCKED, reporting.NOT_REQUIRED):
        # Rule 10.4(5): correcting a rejected record must make it sendable again.
        payload["submit_state"] = reporting.PENDING
        payload["last_errors"] = None
        # The retry budget restarts too, or a record the sweep had given up on
        # would stay given up on even after the host fixed what was wrong.
        payload["submit_attempts"] = 0
    if not db.update_if(
        "guest",
        guest_id,
        payload,
        {"submit_state": guest["submit_state"]},
        extra_where=(
            "NOT EXISTS (SELECT 1 FROM submission_claim "
            "WHERE guest_id = ? AND claimed_at >= ?)"
        ),
        extra_params=(guest_id, time.time() - reporting.SUBMISSION_CLAIM_TTL_SECONDS),
    ):
        return _back(_guest_edit_redirect(guest_id, guest["reservation_id"], return_to), err=_flash(request, "flash.error.guest_changed_retry"))
    db.audit("guest_updated", f"id={guest_id} by=host")
    if reservation:
        reporting.clear_stuck_alert_if_recovered(reservation["id"])
        await run_in_threadpool(
            reporting.submit_stay_if_complete,
            reservation["apartment_id"],
            reservation["id"],
        )
    # "Saved." left the host guessing how far the stay had got. The count is
    # read back after the update, and a stay with no declared guest count has
    # nothing to count against, so it gets the plain confirmation.
    progress = reporting.reservation_progress(reservation) if reservation else None
    if progress and progress["expected"]:
        msg = _flash(
            request,
            "flash.guests.saved",
            filled=progress["filled"],
            expected=progress["expected"],
        )
    else:
        msg = _flash(request, "flash.guests.saved_plain")
    return _back(_guest_edit_redirect(guest_id, guest["reservation_id"], return_to), msg=msg)


@router.post("/guests/{guest_id}/restrict")
async def guest_restrict(guest_id: int, request: Request):
    """Art 18 restriction: freeze processing until the host lifts it (BE-9)."""
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    form = await request.form()
    now = db.utcnow()
    db.update(
        "guest",
        guest_id,
        {
            "restricted_at": now,
            "restricted_reason": _form_str(form, "reason"),
            "updated_at": now,
        },
    )
    db.audit("guest_restricted", f"id={guest_id}")
    return _back(
        f"/reservations/{guest['reservation_id']}", msg=_flash(request, "flash.guest.restricted")
    )


@router.post("/guests/{guest_id}/unrestrict")
async def guest_unrestrict(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    db.update(
        "guest",
        guest_id,
        {"restricted_at": None, "restricted_reason": None, "updated_at": db.utcnow()},
    )
    db.audit("guest_unrestricted", f"id={guest_id}")
    return _back(
        f"/reservations/{guest['reservation_id']}", msg=_flash(request, "flash.guest.unrestricted")
    )


@router.post("/guests/{guest_id}/verify-identity")
async def guest_verify_identity(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    if not validation.guest_is_reportable(guest["nationality"]):
        return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.czech_no_verification"))
    if guest["identity_verified_at"]:
        return _back(f"/guests/{guest_id}", msg=_flash(request, "flash.guests.identity_verified"))
    reservation = db.query_one("SELECT * FROM reservation WHERE id = ?", (guest["reservation_id"],))
    if not reservation:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_stay"))
    form = await request.form()
    return_to = security.safe_local_path(
        str(form.get("return_to") or ""), f"/guests/{guest_id}"
    )
    owner_id = access.owner_id(request)
    reporting.record_host_identity_confirmation(guest_id, owner_id)
    now = db.utcnow()
    if passport_photos.has_photo(guest_id):
        passport_photos.delete_photo(guest_id)
        db.update(
            "guest",
            guest_id,
            {"passport_photo_at": None, "updated_at": now},
        )
    return _back(return_to, msg=_flash(request, "flash.guests.id_check_recorded"))


@router.get("/guests/{guest_id}/passport-photo")
def guest_passport_photo(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest or not reporting.guest_has_passport_photo(guest):
        return Response("Not found.", status_code=404)
    if not access.identity_visible(request, guest_id):
        return Response(
            _flash(request, "identity.hidden"),
            status_code=403,
            media_type="text/plain",
            headers={"Cache-Control": "no-store"},
        )
    payload = passport_photos.read_photo(guest_id)
    if not payload:
        return Response("Not found.", status_code=404)
    content, media_type = payload
    db.audit("passport_photo_viewed", f"guest_id={guest_id}")
    filename = passport_photos.download_filename(guest_id, media_type)
    # WP08: never rendered as a page from our origin. Opened directly, the
    # browser saves the file; an <img> on the host's guest page still shows a
    # (re-encoded) photo, because Content-Disposition does not apply to images
    # embedded in a page. nosniff stops a browser second-guessing the type.
    return Response(
        content,
        media_type=media_type,
        headers={
            "Cache-Control": "no-store",
            "Content-Disposition": f'attachment; filename="{filename}"',
            "X-Content-Type-Options": "nosniff",
            "Content-Security-Policy": "sandbox; default-src 'none'",
        },
    )


@router.post("/guests/{guest_id}/reveal-identity")
async def guest_reveal_identity(guest_id: int, request: Request):
    """Show one guest's identity data to a supporting admin, with a logged reason.

    The reveal lasts for the rest of this impersonation (the guest id joins
    the session payload) and is written to the host's own audit.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    form = await request.form()
    return_to = security.safe_local_path(
        str(form.get("return_to") or ""), f"/guests/{guest_id}"
    )
    if not auth.impersonating(request):
        return _back(return_to)
    reason = auth.impersonation_audit_reason(_form_str(form, "reason"))
    account = auth.current_user(request)
    workspace = auth.workspace_user(request)
    response = _back(return_to, msg=_flash(request, "flash.identity.revealed"))
    auth.attach_session(
        response,
        auth.issue_session(
            account["id"],
            account["session_version"],
            workspace_user_id=workspace["id"],
            impersonation_started_at=auth.impersonation_started_at(request),
            revealed_guest_ids=[*auth.revealed_guest_ids(request), guest_id],
            issued_at=auth.session_issued_at(request),
        ),
    )
    db.audit(
        "guest_identity_revealed",
        f"guest_id={guest_id} reason={reason}",
        owner_user_id=workspace["id"],
    )
    return response


@router.post("/guests/{guest_id}/archive")
async def guest_archive(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/housebook", err=_flash(request, "flash.error.no_such_housebook_guest"))
    if guest["submit_state"] == reporting.SENT:
        return _back(
            f"/guests/{guest_id}",
            err=_flash(request, "flash.error.reported_kept"),
        )
    if guest["archived_at"]:
        return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.already_archived"))
    form = await request.form()
    return_to = security.safe_local_path(str(form.get("return_to") or ""), "/housebook")
    # Archiving hides the record from the house book but keeps it in the
    # database, so the scan of the passport it was checked against must go the
    # same way it does on delete: the photo's only purpose was that check.
    passport_photos.delete_photo(guest_id)
    db.update("guest", guest_id, {"archived_at": db.utcnow(), "updated_at": db.utcnow()})
    db.audit("guest_archived", f"id={guest_id}")
    reservation = db.query_one(
        "SELECT apartment_id FROM reservation WHERE id = ?",
        (guest["reservation_id"],),
    )
    if reservation:
        await run_in_threadpool(
            reporting.submit_stay_if_complete,
            reservation["apartment_id"],
            guest["reservation_id"],
        )
    return _back(return_to, msg=_flash(request, "flash.housebook.archived"))


@router.post("/guests/{guest_id}/unarchive")
async def guest_unarchive(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    return_to = _form_return_to(form, "/housebook")
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/housebook", err=_flash(request, "flash.error.no_such_housebook_guest"))
    if not guest["archived_at"]:
        return _back(return_to, err=_flash(request, "flash.error.not_archived"))
    db.update("guest", guest_id, {"archived_at": None, "updated_at": db.utcnow()})
    db.audit("guest_unarchived", f"id={guest_id}")
    reservation = db.query_one(
        "SELECT apartment_id FROM reservation WHERE id = ?",
        (guest["reservation_id"],),
    )
    if reservation:
        await run_in_threadpool(
            reporting.submit_stay_if_complete,
            reservation["apartment_id"],
            guest["reservation_id"],
        )
    return _back(return_to, msg=_flash(request, "flash.housebook.restored"))


@router.post("/guests/{guest_id}/delete")
def guest_delete(guest_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    if guest["submit_state"] == reporting.SENT:
        return _back(
            f"/guests/{guest_id}",
            err=_flash(request, "flash.error.reported_kept"),
        )
    reservation_id = guest["reservation_id"]
    passport_photos.delete_photo(guest_id)
    db.execute("DELETE FROM guest WHERE id = ?", (guest_id,))
    db.audit("guest_deleted", f"id={guest_id}")
    reservation = db.query_one(
        "SELECT apartment_id FROM reservation WHERE id = ?", (reservation_id,)
    )
    if reservation:
        reporting.submit_stay_if_complete(
            reservation["apartment_id"], reservation_id
        )
    return _back(f"/reservations/{reservation_id}", msg=_flash(request, "flash.guests.removed"))


@router.post("/guests/{guest_id}/resend")
async def guest_resend(guest_id: int, request: Request):
    """Deliberate re-send of one record.

    Kept behind an explicit confirmation because UbyPort treats duplicates as
    uncorrectable errors and repeated unjustified duplicates can cost the host
    their web-service access.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    guest = access.guest(request, guest_id)
    if not guest:
        return _back("/reservations", err=_flash(request, "flash.error.no_such_guest"))
    form = await request.form()
    if not form.get("confirm_duplicate"):
        return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.confirm_duplicate"))
    if reporting.blocked_as_duplicate(guest):
        return _back(
            f"/guests/{guest_id}",
            err=_flash(request, "flash.error.already_reported_duplicate"),
        )
    reservation = db.query_one("SELECT * FROM reservation WHERE id = ?", (guest["reservation_id"],))
    results = await run_in_threadpool(
        reporting.submit_for_apartment,
        reservation["apartment_id"],
        only_guest_ids=[guest_id],
        mode="manual_resend",
        ignore_automation=True,
        allow_resend=True,
    )
    if not results:
        return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.record_not_sendable"))
    db.audit("guest_resent", f"id={guest_id}")
    result = results[0]
    if result.get("state") == "outcome_unknown":
        return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.ubyport_outcome_unknown"))
    if result.get("state") == "transport_error":
        return _back(f"/guests/{guest_id}", err=_transport_flash(request, result))
    if result.get("submitted"):
        return _back(f"/guests/{guest_id}", msg=_flash(request, "flash.guests.resent"))
    return _back(f"/guests/{guest_id}", err=_flash(request, "flash.error.resent_rejected"))


# --- submissions ---------------------------------------------------------


@router.get("/submissions")
def submissions_list(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    rows = db.query(
        # Only what the list renders: s.* would drag every stored receipt PDF
        # (base64) and both SOAP envelopes across for 200 rows.
        "SELECT s.id, s.created_at, s.apartment_id, s.mode, s.guest_ids, s.state, "
        "       s.pseudo_stamp, "
        "       (s.receipt_pdf IS NOT NULL AND TRIM(s.receipt_pdf) != '') AS has_receipt, "
        "       a.internal_name "
        "FROM submission s JOIN apartment a ON a.id = s.apartment_id "
        f"WHERE {db.null_safe_eq('a.owner_user_id')} ORDER BY s.created_at DESC LIMIT 200",
        (access.owner_id(request),),
    )
    receipt_count = sum(1 for row in rows if row["has_receipt"])
    return render(request, "submissions.html", {"rows": rows, "receipt_count": receipt_count})


@router.get("/submissions/{submission_id}")
def submission_detail(submission_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    submission = access.submission(request, submission_id, "s.*, a.internal_name")
    if not submission:
        return _back("/submissions", err=_flash(request, "flash.error.no_such_submission"))
    guest_ids = json.loads(submission["guest_ids"] or "[]")
    guests = []
    if guest_ids:
        marks = ", ".join("?" for _ in guest_ids)
        found = db.query(
            "SELECT g.* FROM guest g "
            "JOIN reservation r ON r.id = g.reservation_id "
            f"WHERE g.id IN ({marks}) AND r.apartment_id = ?",
            [*guest_ids, submission["apartment_id"]],
        )
        # IN (...) does not preserve order and the record errors are positional:
        # record_errors[i] answers for guest_ids[i]. Rebuilding the batch order is
        # what lets the result below come from this submission rather than from
        # the guest's current state.
        by_id = {row["id"]: row for row in found}
        guests = [by_id[guest_id] for guest_id in guest_ids if guest_id in by_id]
    codebook = codelists.error_codebook()
    severities = codelists.error_severities()
    from ..ubyport import errors as uby_errors

    lang = host_i18n.lang_from_request(request)
    header_messages = [
        f"{code}: {uby_errors.describe(code, codebook, lang)}"
        for code in uby_errors.split_codes(submission["header_errors"])
    ]
    raw_record_errors = json.loads(submission["record_errors"] or "[]")
    record_errors = [error for error in raw_record_errors if str(error).strip(" ;")]
    # guest.submit_state is one current pointer that a later resend moves, so
    # reading it here showed "Accepted" for a record this submission refused.
    # The outcome belongs to the submission, and is read from its own errors.
    rows = []
    for index, guest in enumerate(guests):
        error = raw_record_errors[index] if index < len(raw_record_errors) else ""
        state, messages = uby_errors.classify(
            submission["header_errors"], error, codebook, lang, severities=severities
        )
        if state == "accepted":
            result = "accepted"
        elif uby_errors.record_is_duplicate(error, codebook) or any(
            uby_errors.is_duplicate(message) for message in messages
        ):
            result = "duplicate"
        else:
            result = "rejected_final" if state == "not_correctable" else "rejected"
        rows.append({**dict(guest), "result": result, "errors": " | ".join(messages)})
    # A rejected report leads nowhere on its own: the guest data is fixed on the
    # stay, and that is where the batch is sent again. The first guest names it.
    fix_reservation_id = rows[0]["reservation_id"] if rows else None
    return render(
        request,
        "submission_detail.html",
        {
            "submission": submission,
            "guests": rows,
            "header_messages": header_messages,
            "record_errors": record_errors,
            "fix_reservation_id": fix_reservation_id,
        },
    )


# --- house book ----------------------------------------------------------

@router.get("/housebook")
def housebook_view(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    apartment_id = _query_int(request, "apartment")
    date_from = _query_date(request, "from")
    date_to = _query_date(request, "to")
    owner_user_id = access.owner_id(request)
    rows = housebook.housebook_rows(
        apartment_id, date_from or None, date_to or None, owner_user_id=owner_user_id
    )
    archived_rows = housebook.housebook_archived_rows(
        apartment_id, owner_user_id=owner_user_id
    )
    return render(
        request,
        "housebook.html",
        {
            "rows": rows,
            "archived_rows": archived_rows,
            "columns": housebook.HOUSEBOOK_COLUMNS,
            "apartments": access.apartments(request, "id, internal_name"),
            "apartment_id": apartment_id,
            "date_from": date_from,
            "date_to": date_to,
            "retention_years": housebook.RETENTION_YEARS,
            "max_inspection_pdfs": housebook.MAX_INSPECTION_PDFS,
            "period_presets": housebook.period_presets(claim.prague_today()),
        },
    )


# --- alerts and settings -------------------------------------------------

@router.post("/alerts/{alert_id}/dismiss")
def dismiss_alert(alert_id: int, request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    row = access.alert(request, alert_id)
    if not row:
        return Response("No such alert.", status_code=404)
    if row["kind"] == "dates_changed_resign":
        # This card is the filing gate (collect_sendable); dismissing it
        # would let the old dates reach the register.
        if request.headers.get("x-requested-with") == "fetch":
            return Response(status_code=409)
        return _back(_redirect_path_from_referer(request),
                     err=_flash(request, "flash.error.resign_card_locked"))
    if row["kind"] == "submission_outcome_unknown":
        # The card clears by itself when UbyPort answers or the host files by hand (brief 0909).
        from .. import reporting as _reporting
        if _reporting.apartment_in_doubt(row["apartment_id"]):
            if request.headers.get("x-requested-with") == "fetch":
                return Response(status_code=409)
            return _back(_redirect_path_from_referer(request),
                         err=_flash(request, "flash.error.unknown_card_locked"))
    alerts.resolve_by_id(alert_id, user_dismissed=True)
    if row["kind"] == "guest_pin_rotated":
        # One card stands for every property whose PIN was rotated (0148).
        for other in alerts.open_alerts(row["owner_user_id"]):
            if other["kind"] == "guest_pin_rotated":
                alerts.resolve_by_id(other["id"], user_dismissed=True)
    if request.headers.get("x-requested-with") == "fetch":
        return Response(status_code=204)
    return RedirectResponse(_redirect_path_from_referer(request), status_code=303)


SUPPORT_AUDIT_ACTIONS = (
    "impersonation_started",
    "impersonation_stopped",
    "guest_identity_revealed",
)


@router.get("/menu")
def menu_view(request: Request):
    guard = auth.require_login(request)
    if guard:
        return guard
    from .. import claim, cleaning

    owner = access.owner_id(request)
    today = claim.prague_today()
    cleaning_today = None
    try:
        events = cleaning.schedule(owner, today, today)["events"]
        cleaning_today = sum(
            1 for e in events if e.get("kind") == "cleaning" and str(e.get("start", ""))[:10] == today.isoformat()
        )
    except Exception:
        cleaning_today = None
    return render(
        request,
        "menu.html",
        {
            "cleaning_today": cleaning_today,
            "month": reporting.month_summary(owner, today),
        },
    )


SETTINGS_GROUPS = ("account", "security", "phone", "data", "technical", "help")


@router.get("/settings")
def settings_view(request: Request):
    return _settings_page(request, "")


def _settings_page(request: Request, group: str):
    guard = auth.require_login(request)
    if guard:
        return guard
    # "Support sessions": when an admin opened this workspace, left it or ran
    # out of time, revealed a guest, and everything done in between.
    audit_filter = "support" if request.query_params.get("audit") == "support" else ""
    audit_where = ""
    audit_params: tuple = ()
    if audit_filter:
        marks = ", ".join("?" for _ in SUPPORT_AUDIT_ACTIONS)
        audit_where = f" AND (a.impersonator_user_id IS NOT NULL OR a.action IN ({marks}))"
        audit_params = SUPPORT_AUDIT_ACTIONS
    return render(
        request,
        "settings.html",
        {
            "endpoint": config.endpoint_for(),
            "codelists": {
                "countries": codelists.last_fetched(codelists.KIND_COUNTRIES),
                "purposes": codelists.last_fetched(codelists.KIND_PURPOSES),
                "errors": codelists.last_fetched(codelists.KIND_ERRORS),
            },
            "audit": db.query(
                "SELECT a.*, i.username AS impersonator_username FROM audit a "
                "LEFT JOIN user_account i ON i.id = a.impersonator_user_id "
                f"WHERE {db.null_safe_eq('a.owner_user_id')}{audit_where} ORDER BY a.id DESC LIMIT 500",
                (access.owner_id(request), *audit_params),
            ),
            "audit_count": db.query_one(
                f"SELECT COUNT(*) AS n FROM audit a WHERE {db.null_safe_eq('a.owner_user_id')}{audit_where}",
                (access.owner_id(request), *audit_params),
            )["n"],
            "audit_filter": audit_filter,
            "poll_minutes": config.ICAL_POLL_MINUTES,
            "sweep_minutes": config.SUBMIT_SWEEP_MINUTES,
            "mail_backend": mail.backend_name(),
            "console_mail": mail.recent_console_messages(access.owner_id(request)),
            "retention_years": housebook.RETENTION_YEARS,
            "retention_cutoff": housebook.retention_cutoff(),
            "expired_records": len(
                housebook.expired_guest_ids(owner_user_id=access.owner_id(request))
            ),
            "entities_without_contact": db.query(
                "SELECT id, name FROM legal_entity "
                f"WHERE {db.null_safe_eq('owner_user_id')} AND archived_at IS NULL AND "
                "(contact_email IS NULL OR TRIM(contact_email) = '') ORDER BY name",
                (access.owner_id(request),),
            ),
            # 0076: Account settings opens the one business editor when there is one.
            "business_entities": access.entities(request),
            "apartments_without_entity": db.query(
                "SELECT id, internal_name FROM apartment "
                f"WHERE {db.null_safe_eq('owner_user_id')} AND legal_entity_id IS NULL AND active = 1 "
                "ORDER BY internal_name",
                (access.owner_id(request),),
            ),
            "guest_pin_required": config.GUEST_PIN_REQUIRED,
            "retention_last_run": json.loads(
                db.get_setting("retention_last_run") or "null"
            ),
            "retention_due": len(
                housebook.due_guest_ids(
                    within_days=config.RETENTION_NOTICE_DAYS,
                    owner_user_id=access.owner_id(request),
                )
            ),
            "open_dsr_count": db.query_one(
                "SELECT COUNT(*) AS n FROM data_subject_request "
                f"WHERE {db.null_safe_eq('owner_user_id')} AND status IN ('open','extended')",
                (access.owner_id(request),),
            )["n"],
            "backup_status": _backup_status(request),
            "onboarding_emails": _onboarding_emails(request),
            "stay_fee_emails": _stay_fee_emails(request),
            "guest_details_mail": _guest_details_mail(request),
            # WP20: Settings > Privacy, the ad measurement consents given at sign-up.
            "ad_consents": (
                signup.consents_for(access.owner_id(request))
                if access.owner_id(request) is not None else []
            ),
            # Task 0004: Settings > Security lists the real account's passkeys.
            "passkeys": _own_passkeys(request),
            "passkeys_available": passkeys.available(),
            # Brief 0226: Settings > Phone app, urgent alerts on this device.
            "push_available": _push_available(request),
            "push_key": push.public_key() if _push_available(request) else "",
            "push_devices": _own_push_devices(request),
            "group": group,
        },
    )


def _settings_group_view(group: str):
    def view(request: Request):
        return _settings_page(request, group)
    return view


for _group in SETTINGS_GROUPS:
    router.add_api_route(f"/settings/{_group}", _settings_group_view(_group), methods=["GET"])


def _push_available(request: Request) -> bool:
    """Alerts are per person: off while an admin previews another workspace."""
    return bool(push.enabled() and push_routes.own_account(request))


def _own_push_devices(request: Request):
    account = push_routes.own_account(request)
    return push.devices_for(account["id"]) if account and push.enabled() else []


def _own_passkeys(request: Request):
    account = auth.current_user(request)
    return passkeys.for_account(account["id"]) if account else []


def _onboarding_emails(request: Request):
    """The "Setup tips by e-mail" toggle: True or False, None when hidden.

    Only a host sees it, and only on their own account, not in a preview.
    """
    account = auth.current_user(request)
    workspace = auth.workspace_user(request)
    if not account or account["role"] != "host":
        return None
    if workspace and workspace["id"] != account["id"]:
        return None
    return not account["onboarding_emails_opt_out"]


def _stay_fee_emails(request: Request):
    """The "Stay fee report by e-mail" toggle: True or False, None when hidden.

    Same guards as the onboarding switch, and hidden without a fee property.
    """
    account = auth.current_user(request)
    workspace = auth.workspace_user(request)
    if not account or account["role"] != "host":
        return None
    if workspace and workspace["id"] != account["id"]:
        return None
    if not stay_fee_auto.workspace_has_fee_property(account["id"]):
        return None
    return stay_fee_auto.emails_enabled(account["id"])


def _guest_details_mail(request: Request):
    """The "Guest details in the confirmation e-mail" switch: True or False, None when hidden.

    Same guards as the onboarding switch: a host, on their own account, no preview.
    """
    account = auth.current_user(request)
    workspace = auth.workspace_user(request)
    if not account or account["role"] != "host":
        return None
    if workspace and workspace["id"] != account["id"]:
        return None
    return guest_mail_pref.switch_on(account["id"])


def _backup_status(request: Request):
    """The last backup marker, for platform admins only (FE-3)."""
    account = auth.current_user(request)
    if not account or account["role"] != "admin":
        return None
    marker = config.DATA_DIR / "backups" / ".last_success.json"
    try:
        return json.loads(marker.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
