#!/usr/bin/env python3
"""Render stay-page HTML via Go, then capture 390/768/1280 PNGs for phase 2 UX gate."""
from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
OUT = Path(
    os.environ.get(
        "UBYHOST_STAY_PHASE2_SHOT_DIR",
        "/cursor/stores/bc-eb896ed6-3d79-4d49-9708-879bf68d29b0/media/phase-2",
    )
)
WIDTHS = (390, 768, 1280)
HTML_NAMES = (
    "stay-door-codes-guide",
    "stay-codes-external-guide",
    "stay-outside-window",
)
LINT = (REPO / "App/tests/layout_lint.js").read_text()


def main() -> int:
    env = {**os.environ, "UBYHOST_WRITE_STAY_PHASE2_HTML": "1", "UBYHOST_STAY_PHASE2_HTML_DIR": str(OUT)}
    subprocess.check_call(
        ["go", "test", "./internal/web/guest/", "-run", "TestPhase2StayHTMLWrites", "-count=1"],
        cwd=REPO / "go",
        env=env,
    )
    sys.path.insert(0, str(REPO / "App"))
    from tests.go_web_harness import register_static_routes
    from playwright.sync_api import sync_playwright

    OUT.mkdir(parents=True, exist_ok=True)
    findings: list = []
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for name in HTML_NAMES:
            html = (OUT / f"{name}.html").read_text()
            for w in WIDTHS:
                context = browser.new_context(viewport={"width": w, "height": 1200}, java_script_enabled=False)
                register_static_routes(context)
                page = context.new_page()
                page.set_content(html, wait_until="load")
                shot = OUT / f"{name}-{w}.png"
                page.screenshot(path=str(shot), full_page=True)
                result = page.evaluate(LINT)
                if result:
                    findings.extend({"page": f"{name}@{w}", **f} if isinstance(f, dict) else f for f in result)
                context.close()
        browser.close()
    if findings:
        print("layout findings:", findings, file=sys.stderr)
        return 1
    print("shots ok:", OUT)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())