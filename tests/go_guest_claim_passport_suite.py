"""End-to-end Playwright test against the live Go binary for guest claim + Turnstile + passport photo upload."""
from __future__ import annotations

import base64
import datetime
import hashlib
import io
import os
import secrets
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

import psycopg
import pytest
from PIL import Image

from tests.browser_support import chromium_launch_kwargs
from tests.go_web_harness import (
    apply_migrations,
    FIXTURE_SECRET,
    GO_DIR,
    MIGRATIONS_DIR,
    REQUIRE_BROWSER,
    _database_url,
    _fail_or_skip,
    _pick_port,
    _tail,
    register_static_routes,
)

if REQUIRE_BROWSER:
    import playwright.sync_api as sync_api
else:
    sync_api = pytest.importorskip("playwright.sync_api")


def _make_jpeg_bytes() -> bytes:
    buf = io.BytesIO()
    img = Image.new("RGB", (64, 48), color=(40, 120, 200))
    img.save(buf, format="JPEG", quality=85)
    return buf.getvalue()


def _new_guest_context(browser):
    context = browser.new_context(viewport={"width": 390, "height": 844})
    register_static_routes(context)
    context.route(
        "https://challenges.cloudflare.com/turnstile/v0/api.js*",
        lambda route: route.fulfill(
            status=200,
            content_type="application/javascript",
            body="window.__turnstileStub = true;",
        ),
    )
    return context


def _unlock_pin(page, pin: str) -> None:
    page.locator("#pin").fill(pin)
    with page.expect_navigation():
        page.locator('form[action*="/pin"] button[type="submit"]').click()
    page.wait_for_load_state("networkidle")


def _fill_birth_date(page, day: str, month: str, year: str, iso_date: str) -> None:
    if page.locator("#birth_day").count() > 0:
        page.locator("#birth_day").fill(day)
        page.locator("#birth_month").fill(month)
        page.locator("#birth_year").fill(year)
    else:
        page.locator("#birth_date").fill(iso_date)


def _select_nationality(page, code: str, label: str) -> None:
    if page.locator("#nationality_search").is_visible():
        page.locator("#nationality_search").fill(label)
        page.locator(f'[role="option"]:has-text("{label}")').first.click()
    else:
        page.locator("#nationality").select_option(code, force=True)


def _advance_wizard_to(
    page,
    selector: str,
    *,
    fill_address: tuple[str, str] | None = None,
    expected_res_country: str | None = None,
    max_steps: int = 8,
) -> None:
    for _ in range(max_steps):
        if fill_address and page.locator("#res_street").is_visible():
            street, city = fill_address
            page.locator("#res_street").fill(street)
            page.locator("#res_city").fill(city)
            if expected_res_country is not None:
                assert page.locator("#res_country").input_value() == expected_res_country
            if page.locator("#purpose").is_visible() and not page.locator("#purpose").input_value():
                page.locator("#purpose").select_option("10")
        if page.locator(selector).is_visible():
            break
        next_btn = page.locator('.g-wizard-nav button[type="button"].g-btn:not(.secondary):visible')
        if next_btn.count() == 0:
            break
        next_btn.first.click()


@pytest.fixture(scope="module")
def go_guest_web(tmp_path_factory):
    if shutil.which("go") is None:
        _fail_or_skip("go not found in PATH")
    base_url = os.environ.get("UBYHOST_TEST_DATABASE_URL")
    if not base_url:
        _fail_or_skip("UBYHOST_TEST_DATABASE_URL not set")

    db_name = f"ubyhost_guest_e2e_{secrets.token_hex(4)}"
    test_db_url = _database_url(base_url, db_name)

    admin = psycopg.connect(base_url, autocommit=True)
    try:
        admin.execute(f'CREATE DATABASE "{db_name}"')
    finally:
        admin.close()

    work = tmp_path_factory.mktemp("go-guest-e2e")
    binary = work / "ubyhost-web"
    log_file = work / "ubyhost-web.log"
    data_dir = work / "data"
    data_dir.mkdir()

    build = subprocess.run(
        ["go", "build", "-buildvcs=false", "-o", str(binary), "./cmd/ubyhost-web"],
        cwd=GO_DIR,
        capture_output=True,
        text=True,
        timeout=300,
        check=False,
    )
    if build.returncode != 0:
        pytest.fail("go build failed:\n" + _tail(build.stdout + build.stderr))

    apply_migrations(test_db_url)

    today = datetime.date.today()
    date_from = today.isoformat()
    date_to = (today + datetime.timedelta(days=3)).isoformat()
    tok = f"e2eguest{secrets.token_hex(4)}"
    pin = "123456"
    stamp = "2026-01-01T00:00:00+00:00"

    conn = psycopg.connect(test_db_url)
    try:
        with conn.cursor() as cur:
            cur.execute(
                """INSERT INTO user_account (username, password_hash, role, active, session_version, created_at, email)
                   VALUES ('guest_e2e_host', 'x', 'host', 1, 1, %s, 'guest_e2e_host@example.test')
                   RETURNING id""",
                (stamp,),
            )
            host_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO apartment (
                       owner_user_id, internal_name, city_en, active,
                       permalink_token, permalink_pin, passport_photo_policy, created_at
                   )
                   VALUES (%s, 'E2E Guest Flat', 'Prague', 1, %s, %s, 'required_foreign', %s)
                   RETURNING id""",
                (host_id, tok, pin, stamp),
            )
            apt_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO reservation (
                       apartment_id, uid, status, source, date_from, date_to, created_at, updated_at
                   )
                   VALUES (%s, %s, 'active', 'manual', %s, %s, %s, %s)
                   RETURNING id""",
                (apt_id, f"e2e-stay-{tok}", date_from, date_to, stamp, stamp),
            )
            res_id = cur.fetchone()[0]
        conn.commit()
    finally:
        conn.close()

    port = _pick_port()
    base_http = f"http://127.0.0.1:{port}"
    data_key = base64.urlsafe_b64encode(bytes([9]) * 32).decode("ascii")
    proc_env = {
        **os.environ,
        "UBYHOST_DATABASE_URL": test_db_url,
        "UBYHOST_GO_ADDR": f"127.0.0.1:{port}",
        "UBYHOST_MIGRATIONS_DIR": str(MIGRATIONS_DIR.resolve()),
        "UBYHOST_SECRET_KEY": FIXTURE_SECRET,
        "UBYHOST_PUBLIC_BASE_URL": base_http,
        "UBYHOST_DATA_DIR": str(data_dir),
        "UBYHOST_DATA_KEYS": data_key,
        "UBYHOST_DATA_KEY_LEGACY": "0",
        "UBYHOST_GUEST_PIN": "1",
        "UBYHOST_MAIL_BACKEND": "console",
        "UBYHOST_DEPLOYMENT": "production",
        "TURNSTILE_SITE_KEY": "0x4AAAAAAAtestSiteKey",
        "TURNSTILE_SECRET": "0x4AAAAAAAtestSecret",
        "TURNSTILE_HOSTNAMES": "127.0.0.1",
    }

    with open(log_file, "w", encoding="utf-8") as log_handle:
        proc = subprocess.Popen(
            [str(binary)],
            env=proc_env,
            stdout=log_handle,
            stderr=subprocess.STDOUT,
        )

    deadline = time.time() + 20
    healthy = False
    while time.time() < deadline:
        if proc.poll() is not None:
            break
        try:
            with urllib.request.urlopen(f"{base_http}/healthz", timeout=1) as resp:
                if resp.status == 200:
                    healthy = True
                    break
        except (urllib.error.URLError, TimeoutError):
            pass
        time.sleep(0.25)

    if not healthy:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
        pytest.fail("Go binary did not become healthy:\n" + _tail(log_file.read_text(encoding="utf-8", errors="replace")))

    try:
        yield {
            "base_url": base_http,
            "database_url": test_db_url,
            "data_dir": data_dir,
            "token": tok,
            "pin": pin,
            "res_id": res_id,
        }
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        admin = psycopg.connect(base_url, autocommit=True)
        try:
            admin.execute(f'DROP DATABASE "{db_name}" WITH (FORCE)')
        finally:
            admin.close()


def test_go_guest_claim_turnstile_magic_link_and_passport_upload(go_guest_web, tmp_path):
    base_url = go_guest_web["base_url"]
    db_url = go_guest_web["database_url"]
    data_dir: Path = go_guest_web["data_dir"]
    tok = go_guest_web["token"]
    pin = go_guest_web["pin"]
    res_id = go_guest_web["res_id"]

    jpg_path = tmp_path / "passport-sample.jpg"
    jpg_path.write_bytes(_make_jpeg_bytes())

    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        try:
            # 1. Production Turnstile ON on unclaimed stay (behind PIN gate).
            ctx_unclaimed = _new_guest_context(browser)
            page_unclaimed = ctx_unclaimed.new_page()
            resp = page_unclaimed.goto(f"{base_url}/l/{tok}/{res_id}?lang=en")
            assert resp is not None and resp.status == 200
            page_unclaimed.wait_for_load_state("networkidle")
            assert page_unclaimed.locator("#pin").is_visible()
            _unlock_pin(page_unclaimed, pin)

            widget = page_unclaimed.locator('.cf-turnstile[data-sitekey="0x4AAAAAAAtestSiteKey"][data-action="guest_claim"]')
            ts_script = page_unclaimed.locator('script[src="https://challenges.cloudflare.com/turnstile/v0/api.js"]')
            # First claim attempt from a fresh IP skips Turnstile (3-attempt threshold, matching guest PIN).
            assert widget.count() == 0
            assert ts_script.count() == 0

            # After 3 claim_start attempts from the same IP, Turnstile activates on claim & assigned pages.
            now_epoch = datetime.datetime.now(datetime.timezone.utc).timestamp()
            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    for _ in range(3):
                        cur.execute(
                            "INSERT INTO rate_limit_event (scope, key, at) VALUES (%s, %s, %s)",
                            ("claim_start", f"127.0.0.1:claim:{tok}", now_epoch),
                        )
                conn.commit()
            page_unclaimed.reload()
            page_unclaimed.wait_for_load_state("networkidle")
            assert widget.count() == 1
            assert ts_script.count() == 1
            ctx_unclaimed.close()

            # 2. Seed provisional claim with a known magic-link secret and open from a FRESH context
            #    with NO cookies at all (in-app mail browser clicking the magic link behind PIN gate).
            claim_secret = "magic-secret-" + secrets.token_urlsafe(16)
            secret_hash = hashlib.sha256(claim_secret.encode("utf-8")).hexdigest()
            future_iso = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(hours=2)).isoformat()
            now_iso = datetime.datetime.now(datetime.timezone.utc).isoformat()
            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """UPDATE reservation_claim
                           SET state = 'provisional',
                               token_hash = %s,
                               token_version = 1,
                               declared_guests = 2,
                               provisional_until = %s,
                               updated_at = %s
                           WHERE reservation_id = %s""",
                        (secret_hash, future_iso, now_iso, res_id),
                    )
                conn.commit()

            context = _new_guest_context(browser)
            page = context.new_page()

            resp = page.goto(f"{base_url}/l/{tok}/{res_id}/claim?lang=en#c={claim_secret}")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")

            # Redirected to PIN page; signature.js copies #c=<secret> onto input[name="return_to"].
            assert page.locator("#pin").is_visible()
            return_to_val = page.locator('form[action*="/pin"] input[name="return_to"]').input_value()
            assert return_to_val.endswith(f"#c={claim_secret}"), f"return_to missing claim fragment: {return_to_val!r}"

            # Submit PIN -> Go redirects to /claim#c=<secret> (Bug #7), claim.js populates #claim-secret.
            _unlock_pin(page, pin)
            assert f"/l/{tok}/{res_id}/claim" in page.url
            assert page.locator("#claim-secret").input_value() == claim_secret
            assert "#c=" not in page.url

            with page.expect_navigation():
                page.locator('#claim-confirm-form button[type="submit"]').click()
            page.wait_for_load_state("networkidle")

            assert f"/l/{tok}/{res_id}/new" in page.url
            cookies = {c["name"]: c["value"] for c in context.cookies()}
            assert "ubyhost_claim" in cookies and cookies["ubyhost_claim"]

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute("SELECT state FROM reservation_claim WHERE reservation_id = %s", (res_id,))
                    assert cur.fetchone()[0] == "claimed"

            # 3. Guest 1: foreign adult (DEU) with passport photo + canvas signature + legal ack.
            page.locator("#first_name").fill("Erika")
            page.locator("#surname").fill("Mustermann")
            _fill_birth_date(page, "15", "5", "1990", "1990-05-15")
            _select_nationality(page, "DEU", "Germany")
            assert page.locator("#nationality").input_value() == "DEU"
            assert page.locator("#res_country").input_value() == "DEU"
            page.locator("#doc_number").fill("C01X00T47")

            _advance_wizard_to(
                page,
                "#passport-photo-upload",
                fill_address=("Hauptstrasse 5", "Berlin"),
                expected_res_country="DEU",
            )
            assert page.locator("#passport-photo-upload").is_visible()
            assert not page.locator("#passport-photo-upload").get_attribute("hidden")

            page.locator("#passport_photo").set_input_files(str(jpg_path))
            assert page.locator("#passport-file-name").is_visible()
            assert "passport-sample.jpg" in page.locator("#passport-file-name").inner_text()

            _advance_wizard_to(page, "[data-guest-save]", max_steps=4)

            canvas = page.locator("#sig-canvas")
            canvas.scroll_into_view_if_needed()
            page.wait_for_timeout(100)
            box = canvas.bounding_box()
            assert box is not None
            page.mouse.move(box["x"] + 20, box["y"] + 20)
            page.mouse.down()
            page.mouse.move(box["x"] + 120, box["y"] + 60, steps=5)
            page.mouse.up()

            if page.locator("#legal_ack").count() > 0 and page.locator("#legal_ack").is_visible():
                page.locator("#legal_ack").scroll_into_view_if_needed()
                page.locator("#legal_ack").check()

            invalid = page.evaluate("""() => Array.from(document.querySelectorAll('#guest-form :invalid')).map(el => ({id: el.id, name: el.name, msg: el.validationMessage}))""")
            assert invalid == [], f"form has invalid fields before submit: {invalid}"

            with page.expect_navigation():
                page.locator("[data-guest-save]").click()
            page.wait_for_load_state("networkidle")
            assert "saved=1" in page.url, f"guest 1 submission did not save: {page.url}"

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(
                        "SELECT id, nationality, res_country, passport_photo_at FROM guest WHERE reservation_id = %s",
                        (res_id,),
                    )
                    row = cur.fetchone()
                    assert row is not None, "guest 1 row not saved"
                    guest1_id, nat, res_c, photo_at = row
                    assert nat == "DEU"
                    assert res_c == "DEU"
                    assert photo_at is not None and photo_at != ""

            enc_file = data_dir / "passport_photos" / f"{guest1_id}.jpg.enc"
            assert enc_file.is_file() and enc_file.stat().st_size > 0
            orig_photo_bytes = enc_file.read_bytes()

            # 4. Guest 2: under-15 child (CZE) linked to adult Guest 1.
            resp = page.goto(f"{base_url}/l/{tok}/{res_id}/new?lang=en")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")

            page.locator("#first_name").fill("Lukas")
            page.locator("#surname").fill("Mustermann")
            _fill_birth_date(page, "10", "5", "2016", "2016-05-10")
            _select_nationality(page, "CZE", "Czechia")
            assert page.locator("#nationality").input_value() == "CZE"
            page.locator("#doc_number").fill("987654321")

            _advance_wizard_to(
                page,
                "[data-guest-save]",
                fill_address=("Vodickova 10", "Praha"),
                max_steps=8,
            )
            assert page.locator("#u15-block").is_visible()
            page.locator('input[name="child_sign_role"][value="parent"]').check()
            if page.locator("#legal_ack").count() > 0 and page.locator("#legal_ack").is_visible():
                page.locator("#legal_ack").scroll_into_view_if_needed()
                page.locator("#legal_ack").check()

            invalid = page.evaluate("""() => Array.from(document.querySelectorAll('#guest-form :invalid')).map(el => ({id: el.id, name: el.name, msg: el.validationMessage}))""")
            assert invalid == [], f"child form has invalid fields before submit: {invalid}"

            with page.expect_navigation():
                page.locator("[data-guest-save]").click()
            page.wait_for_load_state("networkidle")
            assert "/new" not in page.url, f"child submission stayed on /new: {page.url}"

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """SELECT id, nationality, signed_for_guest_id, signed_for_role
                           FROM guest WHERE reservation_id = %s AND id <> %s""",
                        (res_id, guest1_id),
                    )
                    child_row = cur.fetchone()
                    assert child_row is not None, "guest 2 row not saved"
                    guest2_id, child_nat, signed_for_id, signed_for_role = child_row
                    assert child_nat == "CZE"
                    assert signed_for_id == guest1_id
                    assert signed_for_role == "parent"

            # 5. Edit Guest 1: change res_city WITHOUT re-uploading passport photo -> photo kept.
            resp = page.goto(f"{base_url}/l/{tok}/{res_id}/edit/{guest1_id}?lang=en")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")

            _advance_wizard_to(page, "#res_city", max_steps=6)
            page.locator("#res_city").fill("Munich")
            _advance_wizard_to(page, "[data-guest-save]", max_steps=6)

            if page.locator("#legal_ack").count() > 0 and page.locator("#legal_ack").is_visible():
                if not page.locator("#legal_ack").is_checked():
                    page.locator("#legal_ack").check()

            invalid = page.evaluate("""() => Array.from(document.querySelectorAll('#guest-form :invalid')).map(el => ({id: el.id, name: el.name, msg: el.validationMessage}))""")
            assert invalid == [], f"edit form has invalid fields before submit: {invalid}"

            with page.expect_navigation():
                page.locator("[data-guest-save]").click()
            page.wait_for_load_state("networkidle")
            assert f"/edit/{guest1_id}" not in page.url, f"edit submission stayed on /edit: {page.url}"

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute("SELECT passport_photo_at FROM guest WHERE id = %s", (guest1_id,))
                    row = cur.fetchone()
                    assert row is not None and row[0] is not None and row[0] != ""
            assert enc_file.is_file() and enc_file.read_bytes() == orig_photo_bytes

            # 6. Remove Guest 2 via /remove/{guest2_id}.
            resp = page.goto(f"{base_url}/l/{tok}/{res_id}/remove/{guest2_id}?lang=en")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")
            with page.expect_navigation():
                page.locator("[data-confirm-remove]").click()
            page.wait_for_load_state("networkidle")

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute("SELECT COUNT(*) FROM guest WHERE id = %s", (guest2_id,))
                    assert cur.fetchone()[0] == 0
                    cur.execute("SELECT COUNT(*) FROM guest WHERE id = %s", (guest1_id,))
                    assert cur.fetchone()[0] == 1

            # 7. Stay overview complete in claimed context + assigned.tmpl Turnstile ON in fresh context.
            resp = page.goto(f"{base_url}/l/{tok}/{res_id}?lang=en")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")
            assert "/new" not in page.url
            context.close()

            ctx_assigned = _new_guest_context(browser)
            page_assigned = ctx_assigned.new_page()
            resp = page_assigned.goto(f"{base_url}/l/{tok}/{res_id}?lang=en")
            assert resp is not None and resp.status == 200
            page_assigned.wait_for_load_state("networkidle")
            assert page_assigned.locator("#pin").is_visible()
            _unlock_pin(page_assigned, pin)

            assert page_assigned.locator("#guest_email_resend").count() == 1
            assert page_assigned.locator('.cf-turnstile[data-sitekey="0x4AAAAAAAtestSiteKey"][data-action="guest_claim"]').count() == 1
            assert page_assigned.locator('script[src="https://challenges.cloudflare.com/turnstile/v0/api.js"]').count() == 1
            ctx_assigned.close()
        finally:
            browser.close()
