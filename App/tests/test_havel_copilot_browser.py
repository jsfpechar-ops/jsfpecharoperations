"""Havel Copilot UX browser verification across 390px (phone), 768px (tablet), and 1280px (desktop)."""
from __future__ import annotations

from pathlib import Path

import pytest

sync_api = pytest.importorskip("playwright.sync_api")

from tests import test_havel_browser as hb  # noqa: E402
from tests.test_submission_retry_cap import host  # noqa: E402,F401

origin = hb.origin
_context = hb._context

ARTIFACTS = Path("/opt/cursor/artifacts")


@pytest.mark.parametrize("width", [390, 768, 1280])
def test_havel_copilot_drawer_shortcuts_docking_and_geometry(origin, width):
    ARTIFACTS.mkdir(parents=True, exist_ok=True)
    with sync_api.sync_playwright() as pw:
        browser, context = _context(pw, origin, width)
        page = context.new_page()
        page.goto(origin[0] + "/")
        page.wait_for_load_state("networkidle")

        if width >= 1024:
            # Always-accessible sidebar Ask Havel launcher with Ctrl+J badge
            side_btn = page.locator("[data-havel-side-trigger]")
            sync_api.expect(side_btn).to_be_visible()
            assert "Ask Havel" in side_btn.inner_text()
            sync_api.expect(page.locator("[data-havel-fab]")).to_be_hidden()
            sync_api.expect(page.locator(".side-havel")).to_be_hidden()
            # Open with global Ctrl+J shortcut
            page.keyboard.press("Control+j")
        else:
            sync_api.expect(page.locator("[data-havel-fab]")).to_be_visible()
            page.locator("[data-havel-fab]").click()

        dialog = page.locator("#havel-sheet[open]")
        dialog.wait_for()
        sync_api.expect(dialog.locator("[data-havel-topics]")).to_be_hidden()
        sync_api.expect(dialog.locator("[data-havel-quick-actions] button")).to_have_count(4)
        sync_api.expect(dialog.locator("#havel-message")).to_be_visible()
        sync_api.expect(dialog.locator("[data-havel-head-tools] button")).to_have_count(2)
        sync_api.expect(dialog.locator("[data-havel-context-bar]")).to_be_visible()
        sync_api.expect(dialog.locator("[data-havel-quick-actions] button").first).to_be_visible()

        # Crisp opaque drawer, zero horizontal overflow
        opacity = dialog.evaluate("el => parseFloat(getComputedStyle(el).opacity)")
        assert opacity == 1.0
        assert page.evaluate("document.documentElement.scrollWidth") <= width

        if width >= 1024:
            # Docked split-drawer: main workspace shifts left and does not sit behind the drawer
            d_box = dialog.bounding_box()
            m_box = page.locator("#main-content").bounding_box()
            assert d_box["width"] <= 400
            assert m_box["x"] + m_box["width"] <= d_box["x"] + 2

        page.screenshot(path=str(ARTIFACTS / f"havel-copilot-{width}.png"))

        posts = []
        page.on("request", lambda r: posts.append(r.url) if r.method == "POST" else None)
        with page.expect_request(lambda r: "/havel/stream" in r.url and r.method == "POST"):
            dialog.locator("#havel-message").fill("Enter routing check")
            dialog.locator("#havel-message").press("Enter")
        assert not any(u.rstrip("/").endswith("/havel") for u in posts)

        # Context pill is dismissible
        dialog.locator(".havel-context-clear").click()
        sync_api.expect(dialog.locator("[data-havel-context-bar]")).to_be_hidden()

        # Ctrl+J closes the drawer cleanly on desktop
        if width >= 1024:
            page.keyboard.press("Control+j")
            sync_api.expect(page.locator("#havel-sheet[open]")).to_have_count(0)

        context.close()
        browser.close()
