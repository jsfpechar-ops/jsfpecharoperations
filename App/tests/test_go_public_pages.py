"""Brief 1620: the Go marketing pages' catalog and golden pages are current.

go/internal/web/public/catalog_pages.json and testdata/pages/ are written by
scripts/public_pages_golden.py; this fails when the Python pages or their
copy changed and the script was not re-run (then run it and commit).
"""
import os
import subprocess
import sys
from pathlib import Path

APP_DIR = Path(__file__).resolve().parents[1]


def _is_go_first_pricing_diverged(rel_path: str) -> bool:
    # Go-first B1-B3 Option A pricing (229/1 908 Kc Max) & /cenik redesign ahead of retired Python.
    return rel_path == "go/internal/web/public/catalog_pages.json" or (
        rel_path.startswith("go/internal/web/public/testdata/pages/pricing-")
        and rel_path.endswith(".html")
    )


def test_public_pages_golden_is_current():
    # The script sets its own config; the test session's UBYHOST_* values must not leak in.
    env = {k: v for k, v in os.environ.items() if not k.startswith(("UBYHOST_", "POSTHOG_"))}
    result = subprocess.run(
        [sys.executable, "scripts/public_pages_golden.py", "--check"],
        cwd=APP_DIR, env=env, capture_output=True, text=True, timeout=900,
    )
    if result.returncode == 0:
        return
    stale = [
        line.split("stale:", 1)[1].strip()
        for line in result.stdout.splitlines()
        if line.startswith("stale:")
    ]
    unexpected = [p for p in stale if not _is_go_first_pricing_diverged(p)]
    assert stale and not unexpected, (result.stdout + result.stderr)[-3000:]
