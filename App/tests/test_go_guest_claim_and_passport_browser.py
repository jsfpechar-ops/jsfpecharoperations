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
    APP_DIR,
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

    schema = subprocess.run(
        [sys.executable, "scripts/pg_schema.py", "apply", "--expect-database", db_name],
        cwd=APP_DIR,
        env={**os.environ, "UBYHOST_DATABASE_URL": test_db_url},
        capture_output=True,
        text=True,
        timeout=300,
        check=False,
    )
    if schema.returncode != 0:
        pytest.fail("pg_schema.py apply failed:\n" + _tail(schema.stdout + schema.stderr))

    today = datetime.date.today()
    date_from = today.isoformat()
    date_to = (today + datetime.timedelta(days=3)).isoformat()
    tok = f"e2eguest{secrets.token_hex(4)}"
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
                       permalink_token, passport_photo_policy, created_at
                   )
                   VALUES (%s, 'E2E Guest Flat', 'Prague', 1, %s, 'required_foreign', %s)
                   RETURNING id""",
                (host_id, tok, stamp),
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
        "UBYHOST_GUEST_PIN": "0",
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
    res_id = go_guest_web["res_id"]

    jpg_path = tmp_path / "passport-sample.jpg"
    jpg_path.write_bytes(_make_jpeg_bytes())

    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        try:
            context = browser.new_context(viewport={"width": 390, "height": 844})
            register_static_routes(context)
            context.route(
                "https://challenges.cloudflare.com/turnstile/v0/api.js*",
                lambda route: route.fulfill(status=200, content_type="application/javascript", body="window.__turnstileStub = true;"),
            )
            page = context.new_page()

            # 1. Unclaimed stay renders Turnstile widget AND api.js script tag.
            resp = page.goto(f"{base_url}/l/{tok}/{res_id}?lang=en")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")

            widget = page.locator('.cf-turnstile[data-sitekey="0x4AAAAAAAtestSiteKey"][data-action="guest_claim"]')
            assert widget.count() == 1
            ts_script = page.locator('script[src="https://challenges.cloudflare.com/turnstile/v0/api.js"]')
            assert ts_script.count() == 1

            # 2. Seed a provisional claim with a known magic-link secret and confirm via /claim#c=<secret>.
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
                               declared_guests = 1,
                               provisional_until = %s,
                               updated_at = %s
                           WHERE reservation_id = %s""",
                        (secret_hash, future_iso, now_iso, res_id),
                    )
                conn.commit()

            resp = page.goto(f"{base_url}/l/{tok}/{res_id}/claim?lang=en#c={claim_secret}")
            assert resp is not None and resp.status == 200
            page.wait_for_load_state("networkidle")

            # claim.js should have populated #claim-secret from #c=...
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

            # 3. On /new with passport_photo_policy='required_foreign', select nationality DEU:
            #    - res_country auto-syncs to DEU
            #    - #passport-photo-upload becomes visible
            #    - #passport_photo accepts a JPEG and displays #passport-file-name
            #    - submitting saves guest + encrypted passport photo in PG & data_dir/passport_photos/
            page.locator("#first_name").fill("Erika")
            page.locator("#surname").fill("Mustermann")
            if page.locator("#birth_day").count() > 0:
                page.locator("#birth_day").fill("15")
                page.locator("#birth_month").fill("5")
                page.locator("#birth_year").fill("1990")
            else:
                page.locator("#birth_date").fill("1990-05-15")

            if page.locator("#nationality_search").is_visible():
                page.locator("#nationality_search").fill("Germany")
                page.locator('[role="option"]:has-text("Germany")').first.click()
            else:
                page.locator("#nationality").select_option("DEU", force=True)
            assert page.locator("#nationality").input_value() == "DEU"
            assert page.locator("#res_country").input_value() == "DEU"

            page.locator("#doc_number").fill("C01X00T47")

            # Advance through wizard steps until we reach the passport photo step, filling address along the way.
            for _ in range(6):
                if page.locator("#res_street").is_visible():
                    page.locator("#res_street").fill("Hauptstrasse 5")
                    page.locator("#res_city").fill("Berlin")
                    assert page.locator("#res_country").input_value() == "DEU"
                    if page.locator("#purpose").is_visible() and not page.locator("#purpose").input_value():
                        page.locator("#purpose").select_option("10")
                if page.locator("#passport-photo-upload").is_visible():
                    break
                next_btn = page.locator('.g-wizard-nav button[type="button"].g-btn:not(.secondary):visible')
                if next_btn.count() == 0:
                    break
                next_btn.first.click()

            assert page.locator("#passport-photo-upload").is_visible()
            assert not page.locator("#passport-photo-upload").get_attribute("hidden")

            page.locator("#passport_photo").set_input_files(str(jpg_path))
            assert page.locator("#passport-file-name").is_visible()
            assert "passport-sample.jpg" in page.locator("#passport-file-name").inner_text()

            # Advance to signature & submit step.
            for _ in range(4):
                if page.locator("[data-guest-save]").is_visible():
                    break
                next_btn = page.locator('.g-wizard-nav button[type="button"].g-btn:not(.secondary):visible')
                if next_btn.count() == 0:
                    break
                next_btn.first.click()

            # Draw a signature stroke on #sig-canvas so signature validation passes.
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

            assert "/new" not in page.url, f"form submission stayed on /new: {page.url}"

            with psycopg.connect(db_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(
                        "SELECT id, nationality, res_country, passport_photo_at FROM guest WHERE reservation_id = %s",
                        (res_id,),
                    )
                    row = cur.fetchone()
                    assert row is not None, "guest row not saved"
                    guest_id, nat, res_c, photo_at = row
                    assert nat == "DEU"
                    assert res_c == "DEU"
                    assert photo_at is not None and photo_at != ""

            enc_file = data_dir / "passport_photos" / f"{guest_id}.jpg.enc"
            assert enc_file.is_file() and enc_file.stat().st_size > 0
        finally:
            browser.close()
