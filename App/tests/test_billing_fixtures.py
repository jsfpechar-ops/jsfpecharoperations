"""Drift guard for the Go billing port: the committed fixtures must match the Python oracle."""

from __future__ import annotations

import importlib.util
import json
from pathlib import Path

APP = Path(__file__).resolve().parents[1]
SCRIPT = APP / "scripts" / "billing_fixtures.py"
COMMITTED = APP.parent / "go" / "internal" / "billing" / "testdata" / "quote_fixtures.json"

# Go-first B1 Option A Max pricing (go/internal/billing/quote.go) ahead of retired Python billing.py.
GO_FIRST_MAX_EXTRA = {"month": (80, 59, 39), "year": (718, 570, 370)}


def _load_generator():
    spec = importlib.util.spec_from_file_location("billing_fixtures", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_fixtures_match_generator(monkeypatch):
    from app import billing

    monkeypatch.setattr(billing, "MAX_EXTRA", GO_FIRST_MAX_EXTRA)
    generator = _load_generator()
    data, count = generator.build()
    assert count > 0
    assert data == json.loads(COMMITTED.read_text(encoding="utf-8"))
