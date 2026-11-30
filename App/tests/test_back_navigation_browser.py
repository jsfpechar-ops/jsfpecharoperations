"""Browser and HTTP tests for Turbo history preservation, property 6-pill Back, and return_to links."""
from __future__ import annotations

from datetime import timedelta
import os
import re

import pytest

REQUIRE_BROWSER = os.environ.get("UBYHOST_REQUIRE_BROWSER") == "1"
if REQUIRE_BROWSER:
    import playwright.sync_api as sync_api
else:
    sync_api = pytest.importorskip("playwright.sync_api")

from app import auth, db, deadlines
from tests.test_dashboard_calendar import make_stay
from tests.test_dashboard_calendar_browser import calendar_origin, calendar_workspace, launch  # noqa: F401


def _seed_stay_and_guest(ws):
    prop_id = ws["properties"][0]
    today = deadlines.local_now().date()
    stay_id = make_stay(
        prop_id,
        (today + timedelta(days=2)).isoformat(),
        (today + timedelta(days=5)).isoformat(),
    )
    tiny_png = (
        "data:image/png;base64,"
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
    )
    guest_id = db.insert(
        "guest",
        {
            "reservation_id": stay_id,
            "first_name": "Eva",
            "surname": "Novakova",
            "nationality": "CZE",
            "birth_date": "01011990",
            "res_country": "CZE",
            "purpose": "10",
            "entered_by": "host",
            "signature_png": tiny_png,
            "submit_state": "not_required",
            "is_lead": 1,
            "created_at": db.utcnow(),
            "updated_at": db.utcnow(),
        },
    )
    return prop_id, stay_id, guest_id


def _new_authed_context(browser, origin, client, width, height):
    context = browser.new_context(viewport={"width": width, "height": height})
    context.add_cookies(
        [{"name": auth.SESSION_COOKIE, "value": client.cookies.get(auth.SESSION_COOKIE), "url": origin + "/"}]
    )
    return context


def test_property_door_codes_back_returns_to_property_pills_desktop_and_phone(calendar_workspace, calendar_origin):
    prop_id = calendar_workspace["properties"][0]
    client = calendar_workspace["client"]

    with sync_api.sync_playwright() as playwright:
        browser = launch(playwright)
        try:
            # Desktop (>=768 px): /apartments -> property -> Door codes pill -> Back stays on property (not /apartments)
            ctx = _new_authed_context(browser, calendar_origin, client, 1280, 900)
            page = ctx.new_page()
            page.goto(f"{calendar_origin}/apartments?lang=en")
            page.wait_for_selector(f'a[href="/apartments/{prop_id}"]:visible', timeout=15000)
            page.locator(f'a[href="/apartments/{prop_id}"]:visible').first.click()
            page.wait_for_url(f"**/apartments/{prop_id}", timeout=15000)
            page.wait_for_selector('nav.prop-strip a[href="#sec-lock"]', timeout=15000)

            page.locator('nav.prop-strip a[href="#sec-lock"]').click()
            page.wait_for_function("() => location.hash === '#sec-lock'", timeout=5000)
            assert page.locator("#sec-lock.is-current").count() == 1
            assert page.evaluate("() => !!(history.state && history.state.turbo)")

            page.go_back()
            page.wait_for_function("() => location.hash === ''", timeout=5000)
            assert f"/apartments/{prop_id}" in page.url, page.url
            assert page.locator("#sec-lock.is-current").count() == 0
            assert page.locator("nav.prop-strip").is_visible()

            # Second Back leaves the property back to /apartments
            page.go_back()
            page.wait_for_url("**/apartments*", timeout=15000)
            assert f"/apartments/{prop_id}" not in page.url
            ctx.close()

            # Phone (<768 px): /apartments -> property -> Door codes pill -> Back closes section and stays on 6 pills
            ctx = _new_authed_context(browser, calendar_origin, client, 390, 900)
            page = ctx.new_page()
            page.goto(f"{calendar_origin}/apartments?lang=en")
            page.wait_for_selector(f'a[href="/apartments/{prop_id}"]:visible', timeout=15000)
            page.locator(f'a[href="/apartments/{prop_id}"]:visible').first.click()
            page.wait_for_url(f"**/apartments/{prop_id}", timeout=15000)
            page.wait_for_selector('nav.prop-strip a[href="#sec-lock"]', timeout=15000)

            page.locator('nav.prop-strip a[href="#sec-lock"]').click()
            page.wait_for_function("() => location.hash === '#sec-lock' && document.getElementById('sec-lock').open", timeout=5000)

            page.go_back()
            page.wait_for_function(
                "() => location.hash === '' && !document.getElementById('sec-lock').open",
                timeout=5000,
            )
            assert f"/apartments/{prop_id}" in page.url, page.url
            assert page.locator("nav.prop-strip").is_visible()
            ctx.close()
        finally:
            browser.close()


def test_dashboard_turbo_state_survives_calendar_load_and_back_navigation(calendar_workspace, calendar_origin):
    _prop_id, stay_id, _guest_id = _seed_stay_and_guest(calendar_workspace)
    client = calendar_workspace["client"]

    with sync_api.sync_playwright() as playwright:
        browser = launch(playwright)
        try:
            ctx = _new_authed_context(browser, calendar_origin, client, 1280, 900)
            page = ctx.new_page()
            page.goto(f"{calendar_origin}/?cal_view=calendar&lang=en")
            page.wait_for_selector("[data-calendar]", timeout=15000)
            page.wait_for_timeout(400)
            # Calendar rememberURL() must keep Turbo history state intact.
            assert page.evaluate("() => !!(history.state && history.state.turbo)")

            page.goto(f"{calendar_origin}/?lang=en")
            page.wait_for_selector(f'a[href^="/reservations/{stay_id}"]', timeout=15000)
            page.locator(f'a[href^="/reservations/{stay_id}"]').first.click()
            page.wait_for_url(re.compile(rf"/reservations/{stay_id}(\?|$)"), timeout=15000)
            page.wait_for_selector(".host-stay-detail", timeout=15000)

            page.go_back()
            page.wait_for_selector(".host-stay-detail", state="detached", timeout=15000)
            assert f"/reservations/{stay_id}" not in page.url
            ctx.close()
        finally:
            browser.close()


def test_return_to_links_preserved_across_guest_entities_property_stay_and_invoices(calendar_workspace):
    client = calendar_workspace["client"]
    prop_id, stay_id, guest_id = _seed_stay_and_guest(calendar_workspace)
    entity_id = db.query_one("SELECT legal_entity_id FROM apartment WHERE id = ?", (prop_id,))["legal_entity_id"]

    # 1. Guest edit honors ?return_to=/housebook (and rejects foreign URLs)
    resp = client.get(f"/guests/{guest_id}?return_to=/housebook&lang=en")
    assert resp.status_code == 200
    assert 'href="/housebook"' in resp.text
    assert 'name="return_to" value="/housebook"' in resp.text

    evil = client.get(f"/guests/{guest_id}?return_to=https://evil.example/x&lang=en")
    assert evil.status_code == 200
    assert "evil.example" not in evil.text
    assert f'href="/reservations/{stay_id}"' in evil.text

    # POST update preserves ?return_to=/housebook
    csrf_match = re.search(r'name="_csrf"\s+value="([^"]+)"', resp.text)
    assert csrf_match, "missing _csrf token on guest form"
    csrf = csrf_match.group(1)
    # Validation re-render (200) keeps return_to=/housebook
    bad_upd = client.post(
        f"/guests/{guest_id}",
        data={"_csrf": csrf, "return_to": "/housebook", "surname": ""},
        follow_redirects=False,
    )
    assert bad_upd.status_code == 200
    assert 'href="/housebook"' in bad_upd.text
    assert 'name="return_to" value="/housebook"' in bad_upd.text

    # Successful POST update (303) preserves ?return_to=/housebook
    stay_row = db.query_one("SELECT date_from, date_to FROM reservation WHERE id = ?", (stay_id,))
    upd = client.post(
        f"/guests/{guest_id}",
        data={
            "_csrf": csrf,
            "return_to": "/housebook",
            "surname": "Novakova",
            "first_name": "Eva",
            "nationality": "CZE",
            "birth_date": "01.01.1990",
            "res_country": "CZE",
            "res_street": "Korunni 1",
            "res_city": "Praha",
            "doc_number": "123456789",
            "stay_from": stay_row["date_from"],
            "stay_to": stay_row["date_to"],
            "purpose": "10",
            "doc_type": "passport",
        },
        follow_redirects=False,
    )
    assert upd.status_code == 303, re.findall(r'class="ui-error"[^>]*>([^<]+)', upd.text)
    assert "return_to=%2Fhousebook" in upd.headers["location"]

    # 2. Entities top back arrow honors ?next=... and defaults to /settings
    ent_next = client.get(f"/entities?edit={entity_id}&next=/apartments/{prop_id}&lang=en")
    assert ent_next.status_code == 200
    assert f'<a class="airbnb-back" href="/apartments/{prop_id}"' in ent_next.text

    ent_def = client.get("/entities?lang=en")
    assert ent_def.status_code == 200
    assert '<a class="airbnb-back" href="/settings"' in ent_def.text

    # 3. Property detail top back arrow honors ?return_to=... and defaults to /apartments
    prop_ret = client.get(f"/apartments/{prop_id}?return_to=/reservations/{stay_id}&lang=en")
    assert prop_ret.status_code == 200
    assert f'<a class="airbnb-back" href="/reservations/{stay_id}"' in prop_ret.text

    prop_def = client.get(f"/apartments/{prop_id}?lang=en")
    assert prop_def.status_code == 200
    assert '<a class="airbnb-back" href="/apartments"' in prop_def.text

    # 4. Stay detail preserves ?return_to=/ across guest/action links and fixes desktop crumb label
    stay_resp = client.get(f"/reservations/{stay_id}?return_to=/&lang=en")
    assert stay_resp.status_code == 200
    assert '<a class="airbnb-back" href="/"' in stay_resp.text
    assert '<div class="crumb"><a href="/">Back</a>' in stay_resp.text
    assert f'href="/guests/{guest_id}?return_to=/reservations/{stay_id}%3Freturn_to%3D/"' in stay_resp.text

    # 5. Invoice new preserves ?return_to= across entity redirect and sets Back URL
    inv_redir = client.get(
        f"/invoices/new?reservation_id={stay_id}&return_to=/reservations/{stay_id}",
        follow_redirects=False,
    )
    assert inv_redir.status_code == 303
    assert f"return_to=%2Freservations%2F{stay_id}" in inv_redir.headers["location"]
    inv_form = client.get(inv_redir.headers["location"] + "&lang=en")
    assert inv_form.status_code == 200
    assert f'href="/reservations/{stay_id}"' in inv_form.text
