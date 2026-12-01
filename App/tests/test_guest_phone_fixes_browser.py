"""Browser E2E tests and 390px screenshots for phone UI fixes:
1. Neutral 6-digit PIN boxes (no green before verification) + auto-submit (skipped when Turnstile present).
2. Step 1 birth-date calendar validation rejecting invalid dates like 13.85.2177 before advancing to Step 2.
"""
from __future__ import annotations

import os
import socket
import threading
import time
from datetime import timedelta
from pathlib import Path

import pytest

sync_api = pytest.importorskip("playwright.sync_api")

from app import claim, config, db, mail
from tests.browser_support import chromium_launch_kwargs

REQUIRE_BROWSER = bool(os.environ.get("UBYHOST_REQUIRE_BROWSER"))


def _free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


@pytest.fixture(scope="module")
def live_server():
    import uvicorn
    from app.main import app

    db.init_db()
    port = _free_port()
    server = uvicorn.Server(uvicorn.Config(app, host="127.0.0.1", port=port, log_level="error"))
    thread = threading.Thread(target=server.run, daemon=True)
    thread.start()
    deadline = time.time() + 15
    while not server.started and time.time() < deadline:
        time.sleep(0.05)
    if not server.started:
        pytest.fail("the test server did not start")
    yield f"http://127.0.0.1:{port}"
    server.should_exit = True
    thread.join(timeout=5)


@pytest.fixture(scope="module")
def browser():
    with sync_api.sync_playwright() as playwright:
        try:
            chromium = playwright.chromium.launch(**chromium_launch_kwargs())
        except Exception as exc:
            if REQUIRE_BROWSER:
                raise
            pytest.skip(f"Chromium is not available: {exc}")
        yield chromium
        chromium.close()


def _shots_dir(tmp_path: Path) -> Path:
    raw = os.environ.get("UBYHOST_SHOTS_DIR")
    out = Path(raw) if raw else (tmp_path / "shots-phone")
    out.mkdir(parents=True, exist_ok=True)
    return out


def _seed_stay(token: str, pin: str = ""):
    now = db.utcnow()
    today = claim.prague_today()
    entity = db.insert(
        "legal_entity",
        {
            "name": "Phone Fix Test s.r.o.",
            "contact_email": "host@example.test",
            "contact_phone": "+420 777 000 000",
            "created_at": now,
        },
    )
    apartment = db.insert(
        "apartment",
        {
            "legal_entity_id": entity,
            "internal_name": "Phone Fix Loft",
            "permalink_token": token,
            "permalink_window_days": 14,
            "permalink_pin": pin,
            "created_at": now,
        },
    )
    stay = db.insert(
        "reservation",
        {
            "apartment_id": apartment,
            "source": "airbnb",
            "uid": f"uid-{token}",
            "date_from": today.isoformat(),
            "date_to": (today + timedelta(days=3)).isoformat(),
            "declared_guests": 1,
            "status": "active",
            "created_at": now,
            "updated_at": now,
        },
    )
    return apartment, stay


def test_pin_neutral_color_and_six_digit_autosubmit(live_server, browser, tmp_path, monkeypatch):
    monkeypatch.setattr(config, "GUEST_PIN_REQUIRED", True)
    token = "phone-fix-pin-tok1"
    _seed_stay(token, pin="482913")
    shots = _shots_dir(tmp_path)

    # 1. With Turnstile widget present: neutral 6-digit color, NO auto-submit.
    ctx = browser.new_context(viewport={"width": 390, "height": 844})
    page = ctx.new_page()
    try:
        page.goto(f"{live_server}/l/{token}?lang=en", wait_until="networkidle")
        assert page.locator(".g-pin-cells .g-pin-cell").count() == 6
        assert page.locator('form button[type="submit"]').is_visible()

        # Simulate Turnstile widget present (as rendered after 3 failures) so we can
        # inspect the 6-digit neutral state and confirm auto-submit is skipped.
        page.evaluate(
            """() => {
              const f = document.querySelector('form[action*="/pin"]');
              const d = document.createElement('div');
              d.className = 'cf-turnstile';
              f.insertBefore(d, f.querySelector('button[type="submit"]'));
            }"""
        )
        page.fill("#pin", "999999")
        page.wait_for_timeout(300)
        # Still on PIN page (not auto-submitted when Turnstile is present).
        assert page.locator("#pin").count() == 1
        assert page.locator(".g-pin-cells.is-complete").count() == 1

        colors = page.evaluate(
            """() => {
              const cell = document.querySelector('.g-pin-cells.is-complete .g-pin-cell');
              const cs = getComputedStyle(cell);
              const root = getComputedStyle(document.documentElement);
              return {
                border: cs.borderColor,
                bg: cs.backgroundColor,
                color: cs.color,
                green: root.getPropertyValue('--green').trim(),
                greenBg: root.getPropertyValue('--green-bg').trim()
              };
            }"""
        )
        # Must NOT paint green (tokens --green is #15803d -> rgb(21, 128, 61), --green-bg is #ecfdf5).
        assert "128, 61" not in colors["border"], colors
        assert "128, 61" not in colors["color"], colors
        assert "236, 253, 245" not in colors["bg"], colors

        page.screenshot(path=str(shots / "guest-pin-neutral-390.png"), full_page=True)
    finally:
        ctx.close()

    # 2. Without Turnstile: entering the 6th digit auto-submits the form without clicking Continue.
    ctx2 = browser.new_context(viewport={"width": 390, "height": 844})
    page2 = ctx2.new_page()
    try:
        page2.goto(f"{live_server}/l/{token}?lang=en", wait_until="networkidle")
        with page2.expect_navigation(timeout=10000):
            page2.fill("#pin", "482913")
        # Valid PIN redirected past the PIN gate onto the stay/claim page.
        assert page2.locator("#pin").count() == 0
    finally:
        ctx2.close()


@pytest.mark.parametrize("with_elderly_js", [False, True])
def test_step1_rejects_invalid_birth_date_before_step2(live_server, browser, tmp_path, monkeypatch, with_elderly_js):
    monkeypatch.setattr(config, "GUEST_PIN_REQUIRED", False)
    monkeypatch.setattr(mail, "mail_enabled", lambda: False)
    token = f"phone-fix-dob-{'el' if with_elderly_js else 'sig'}"
    _, stay = _seed_stay(token)
    shots = _shots_dir(tmp_path)

    for lang in ("en", "cs"):
        ctx = browser.new_context(viewport={"width": 390, "height": 844})
        page = ctx.new_page()
        try:
            page.goto(f"{live_server}/l/{token}/{stay}/new?lang={lang}", wait_until="networkidle")
            if with_elderly_js:
                page.add_style_tag(url=f"{live_server}/static/guest-elderly.css")
                page.add_script_tag(url=f"{live_server}/static/guest-elderly.js")
                page.wait_for_timeout(100)

            assert page.locator("#guest-form").get_attribute("data-active-step") == "0"
            page.fill("#first_name", "Jan")
            page.fill("#surname", "Novak")
            page.select_option("#nationality", "DEU", force=True)

            # Invalid calendar date 13.85.2177 MUST NOT advance to Step 2.
            page.fill("#birth_date", "13.85.2177")
            page.locator('[data-guest-step]:not([hidden]) .g-wizard-nav .g-btn:not(.secondary)').click()
            page.wait_for_timeout(150)

            assert page.locator("#guest-form").get_attribute("data-active-step") == "0"
            assert page.locator("#birth_date").get_attribute("aria-invalid") == "true"
            err_loc = page.locator("#birth_date").locator("xpath=ancestor::div[contains(@class,'g-field')]").locator(".g-field-inline-err")
            assert err_loc.count() == 1
            err_text = err_loc.inner_text().strip()
            assert err_text, "expected non-empty localized inline error"

            if with_elderly_js:
                shot_name = (
                    "guest-step1-invalid-dob-390.png"
                    if lang == "en"
                    else "guest-step1-invalid-dob-cs-390.png"
                )
                page.screenshot(path=str(shots / shot_name), full_page=True)

            # Non-existent leap day and future date must also stay on Step 1.
            for bad in ("29.02.2023", "01.01.2099"):
                page.fill("#birth_date", bad)
                page.locator('[data-guest-step]:not([hidden]) .g-wizard-nav .g-btn:not(.secondary)').click()
                page.wait_for_timeout(100)
                assert page.locator("#guest-form").get_attribute("data-active-step") == "0"

            # Valid birth date clears the error and advances cleanly to Step 2.
            page.fill("#birth_date", "14.05.1990")
            page.locator('[data-guest-step]:not([hidden]) .g-wizard-nav .g-btn:not(.secondary)').click()
            page.wait_for_timeout(150)
            assert page.locator("#guest-form").get_attribute("data-active-step") == "1"
        finally:
            ctx.close()
