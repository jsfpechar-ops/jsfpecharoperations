"""Self sign-up pages and the admin side of the Google Ads import (WP20).

Every route here answers 404 while ``UBYHOST_SIGNUP_ENABLED`` is off. The
module is included from ``admin.router``, so the host POST CSRF protection
applies to the forms here as well.
"""
from __future__ import annotations

import re

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import RedirectResponse, Response
from starlette.concurrency import run_in_threadpool

from .. import access, auth, db, host_i18n, login_link, mail, rate_limit, signup, signup_selection, turnstile
from ..templating import render
from .admin_accounts import _keep_login_language, _require_admin
from .admin_helpers import back as _back
from .admin_helpers import flash as _flash
from .admin_helpers import form_str as _form_str

router = APIRouter()


def _workspace_from_email(email: str) -> str:
    """Default workspace name for a sign-up that gave none: the e-mail's local part."""
    local, _, domain = email.partition("@")
    # A plus-tag (anna+airbnb@) is a mailbox filter, not part of the name.
    name = local.split("+", 1)[0]
    name = re.sub(r"[._\-]+", " ", name)
    name = " ".join(name.split())[: signup.WORKSPACE_MAX].strip()
    return name or domain[: signup.WORKSPACE_MAX]


def _require_enabled() -> None:
    if not signup.enabled():
        raise HTTPException(status_code=404)


def _form_context(request: Request, attr: dict, consents=None, selection=None, **extra) -> dict:
    lang = host_i18n.resolve_language(request, default=host_i18n.PUBLIC_DEFAULT_LANGUAGE)
    selection = signup_selection.clean(selection or {})
    href = signup.signup_href(lang, {**attr, **selection})
    consents = consents or {}
    # One optional box per ad platform the visitor's click came from, and none
    # at all without a click: there is nothing to consent to.
    boxes = [
        {
            "platform": platform,
            "field": signup.CONSENT_FIELDS[platform],
            "checked": bool(consents.get(platform)),
            **signup.consent_label(platform, lang),
        }
        for platform in signup.click_platforms(signup.read_click(attr.get("click")))
    ]
    return {
        "attr": attr,
        "selection": selection,
        "consent_boxes": boxes,
        # The language switch posts back to this address, so the click value
        # and the campaign labels survive a change of language.
        "lang_next": href,
        **extra,
    }


@router.get("/signup")
def signup_form(request: Request):
    _require_enabled()
    if auth.current_user(request):
        return RedirectResponse("/", status_code=303)
    attr = signup.attribution(request.query_params, mint=True)
    return render(request, "signup.html", _form_context(request, attr, selection=request.query_params))


@router.post("/signup")
async def signup_submit(request: Request):
    _require_enabled()
    form = await request.form()
    attr = signup.attribution(form)
    selection = signup_selection.clean(form)
    email = mail.normalise_email(_form_str(form, "email"))
    raw_email = _form_str(form, "email")[:254]
    workspace = " ".join(_form_str(form, "workspace").split())
    click = signup.read_click(attr.get("click"))
    consents = {
        platform: _form_str(form, signup.CONSENT_FIELDS[platform]) == "1"
        for platform in signup.click_platforms(click)
    }
    # Unticked (the default) means no tips or news: stored as the opt-out flag.
    marketing_opt_in = _form_str(form, "marketing_opt_in") == "1"
    lang = host_i18n.resolve_language(request, default=host_i18n.PUBLIC_DEFAULT_LANGUAGE)

    def again(error: str, status_code: int, field: str = ""):
        return render(
            request,
            "signup.html",
            _form_context(
                request,
                attr,
                consents,
                selection=selection,
                error=error,
                error_field=field,
                email=raw_email,
                workspace=workspace,
                marketing_opt_in=marketing_opt_in,
            ),
            status_code=status_code,
        )

    if not await run_in_threadpool(turnstile.verify, request, form.get("cf-turnstile-response"), "host_signup"):
        return again("signup.error.turnstile", 403)
    ip_key = rate_limit.client_key(request)
    if signup.rate_limited(ip_key, email):
        return again("signup.error.rate_limited", 429)
    signup.record_attempt(ip_key, email)
    if not email:
        return again("signup.error.email", 400, "email")
    if not workspace:
        workspace = _workspace_from_email(email)
    if len(workspace) > signup.WORKSPACE_MAX:
        return again("signup.error.workspace", 400, "workspace")
    if _form_str(form, "accept") != "1":
        return again("signup.error.accept", 422, "accept")
    signup.register(
        email=email,
        workspace=workspace,
        selection=selection,
        attr=attr,
        consents=consents,
        onboarding_opt_out=not marketing_opt_in,
        lang=lang,
        request=request,
    )
    # The same page whatever ``register`` found: no account enumeration.
    return render(request, "signup_sent.html", {"email": email})


@router.get("/signup/verify")
def signup_verify_form(request: Request):
    _require_enabled()
    token = request.query_params.get("t", "")
    account = signup.pending_account(token)
    if not account:
        return render(request, "signup_verify.html", {"expired": True}, status_code=410)
    return render(request, "signup_verify.html", {"token": token})


@router.post("/signup/verify")
async def signup_verify_submit(request: Request):
    _require_enabled()
    form = await request.form()
    token = _form_str(form, "t")
    ip_key = rate_limit.client_key(request)
    if login_link.consume_blocked(ip_key):
        return render(
            request,
            "signup_verify.html",
            {"token": token, "error": "signup.verify.locked"},
            status_code=429,
        )
    account = signup.pending_account(token)
    if not account or not signup.activate(account):
        login_link.record_consume_failure(ip_key)
        return render(request, "signup_verify.html", {"expired": True}, status_code=410)
    refreshed = db.query_one("SELECT * FROM user_account WHERE id = ?", (account["id"],))
    destination = "/"
    response = RedirectResponse(destination, status_code=303)
    auth.attach_session(
        response, auth.issue_session(refreshed["id"], refreshed["session_version"])
    )
    _keep_login_language(request, response)
    db.audit("login", "method=signup_link", actor=refreshed["username"], owner_user_id=refreshed["id"])
    return response


@router.post("/admin/ads-conversions.csv")
async def ads_conversions_csv(request: Request):
    """The Google Ads click-conversion file. A POST, because it marks rows exported."""
    _require_enabled()
    account, guard = _require_admin(request)
    if guard:
        return guard
    form = await request.form()
    again = _form_str(form, "again") == "1"
    body, count = signup.export_conversions(again=again)
    db.audit(
        "ads_conversions_exported",
        detail=f"rows={count}; again={'yes' if again else 'no'}",
        actor=account["username"],
    )
    return Response(
        body,
        media_type="text/csv; charset=utf-8",
        headers={
            "Content-Disposition": 'attachment; filename="ubyhost-ads-conversions.csv"',
            "Cache-Control": "no-store",
        },
    )


@router.post("/admin/users/{user_id}/ads-consent/withdraw")
async def ads_consent_withdraw(user_id: int, request: Request):
    """An admin withdraws consent for a host who asked by e-mail."""
    account, guard = _require_admin(request)
    if guard:
        return guard
    form = await request.form()
    platform = _form_str(form, "platform", signup.GOOGLE)
    if platform not in signup.PLATFORMS:
        raise HTTPException(status_code=400)
    signup.withdraw_consent(user_id, platform, actor=account["username"])
    return _back(f"/admin/customers/{user_id}", msg=_flash(request, f"flash.signup.consent_withdrawn.{platform}"))


@router.post("/settings/privacy/ad-consent")
async def ad_consent_settings(request: Request):
    """Settings > Privacy: the host turns an ad measurement consent off.

    Works whether or not sign-up is switched on: a consent given while it was
    on must stay withdrawable. Turning it back on is not offered, because the
    identifier is deleted the moment it is turned off.
    """
    guard = auth.require_login(request)
    if guard:
        return guard
    form = await request.form()
    platform = _form_str(form, "platform")
    if platform not in signup.PLATFORMS:
        raise HTTPException(status_code=400)
    owner_id = access.owner_id(request)
    if owner_id is not None and _form_str(form, "enabled") != "1":
        account = auth.current_user(request)
        if signup.withdraw_consent(owner_id, platform, actor=account["username"]):
            return _back(
                "/settings#settings-privacy",
                msg=_flash(request, f"flash.signup.consent_withdrawn.{platform}"),
            )
    return _back("/settings#settings-privacy")
