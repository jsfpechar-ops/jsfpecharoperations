"""Phase 3 guest guide layout screenshots (executor brief)."""
from __future__ import annotations

import os
from pathlib import Path

os.environ.setdefault("UBYHOST_APIFY_TOKEN", "harness-apify-token")

import psycopg
import pytest

pytest_plugins = ("tests.go_web_harness",)

sync_api = pytest.importorskip("playwright.sync_api")

from tests.browser_support import chromium_launch_kwargs
from tests.go_web_harness import SHOT_WIDTHS, assert_no_layout_findings, lint_go_paths, register_static_routes, settle_motion


def _shots_dir(tmp_path: Path) -> Path:
    raw = os.environ.get("UBYHOST_SHOTS_DIR")
    if raw:
        out = Path(raw)
    else:
        out = tmp_path / "phase-3-shots"
    out.mkdir(parents=True, exist_ok=True)
    return out


def _shot(page, media: Path, name: str) -> None:
    w = page.viewport_size["width"]
    page.screenshot(path=str(media / f"{name}-{w}.png"), full_page=True)


def test_phase3_guide_pages_layout_and_screenshots(go_web, go_cookie, tmp_path):
    apt = go_web["apartment_id"]
    db = go_web["database_url"]
    base = go_web["base_url"]
    media = _shots_dir(tmp_path)
    paths: dict[str, str] = {}
    with psycopg.connect(db) as conn, conn.cursor() as cur:
        cur.execute("SELECT id FROM guide_item WHERE apartment_id = %s AND kind = 'wifi'", (apt,))
        row = cur.fetchone()
    item_id = row[0] if row else None

    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        for width in SHOT_WIDTHS:
            with psycopg.connect(db) as conn, conn.cursor() as cur:
                cur.execute(
                    "UPDATE apartment SET guide_published = FALSE, guide_external_url = NULL WHERE id = %s",
                    (apt,),
                )
                conn.commit()

            context = browser.new_context(viewport={"width": width, "height": 900})
            register_static_routes(context)
            context.add_cookies(
                [
                    {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                    {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
                ]
            )
            page = context.new_page()

            page.goto(f"{base}/apartments/{apt}/guide")
            page.wait_for_load_state("networkidle")
            _shot(page, media, "guide-draft-off")
            paths["guide-draft"] = f"/apartments/{apt}/guide"

            with psycopg.connect(db) as conn, conn.cursor() as cur:
                cur.execute("UPDATE apartment SET guide_published = TRUE WHERE id = %s", (apt,))
                cur.execute(
                    "UPDATE guide_item SET state = 'done', steps = %s WHERE apartment_id = %s AND kind IN ('checkin','wifi','keys','heating','emergency','checkout')",
                    ("Network: HomeWiFi\nPassword: guest-pass-123", apt),
                )
                conn.commit()
            page.goto(f"{base}/apartments/{apt}/guide")
            page.wait_for_load_state("networkidle")
            _shot(page, media, "guide-turned-on")
            paths["guide-on"] = f"/apartments/{apt}/guide"

            with psycopg.connect(db) as conn, conn.cursor() as cur:
                cur.execute(
                    "UPDATE apartment SET guide_external_url = %s WHERE id = %s",
                    ("https://www.notion.so/page", apt),
                )
                conn.commit()
            page.goto(f"{base}/apartments/{apt}/guide")
            page.wait_for_load_state("networkidle")
            _shot(page, media, "guide-external")
            paths["guide-ext"] = f"/apartments/{apt}/guide"

            if item_id:
                page.goto(f"{base}/apartments/{apt}/guide/{item_id}")
                page.wait_for_load_state("networkidle")
                _shot(page, media, "guide-card-wifi")
                paths["guide-card"] = f"/apartments/{apt}/guide/{item_id}"

            context.close()
        browser.close()

    findings = lint_go_paths(go_web, paths, go_cookie)
    assert_no_layout_findings(findings)


def test_phase3_guest_guide_jump_pills_screenshot(go_web, go_cookie, tmp_path):
    apt = go_web["apartment_id"]
    db = go_web["database_url"]
    base = go_web["base_url"]
    media = _shots_dir(tmp_path)
    with psycopg.connect(db) as conn, conn.cursor() as cur:
        cur.execute("UPDATE apartment SET guide_published = TRUE WHERE id = %s", (apt,))
        cur.execute("UPDATE guide_item SET state = 'done' WHERE apartment_id = %s", (apt,))
        cur.execute("SELECT guide_token FROM apartment WHERE id = %s", (apt,))
        row = cur.fetchone()
    assert row, "guide_token missing"
    token = row[0]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        for width in SHOT_WIDTHS:
            context = browser.new_context(viewport={"width": width, "height": 900})
            register_static_routes(context)
            page = context.new_page()
            page.goto(f"{base}/g/{token}?lang=en")
            page.wait_for_load_state("networkidle")
            settle_motion(page)
            overflow = page.evaluate(
                "() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1"
            )
            assert not overflow, f"guest guide sideways scroll at {width}px"
            _shot(page, media, "guest-guide-pills")
            context.close()
        browser.close()