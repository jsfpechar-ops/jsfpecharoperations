"""go/internal/billing/engine_test.go reads go/internal/billing/testdata/engine_golden.json."""

import importlib.util
from pathlib import Path

APP_DIR = Path(__file__).resolve().parents[1]


def _load_generator():
    spec = importlib.util.spec_from_file_location(
        "billing_engine_golden", APP_DIR / "scripts" / "billing_engine_golden.py"
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


# Go-first B1 Option A Max pricing (go/internal/billing/quote.go) ahead of retired Python billing.py.
GO_FIRST_MAX_EXTRA = {"month": (80, 59, 39), "year": (718, 570, 370)}


def test_billing_engine_golden_matches_python_billing(monkeypatch, tmp_path):
    from app import billing, config

    monkeypatch.setattr(config, "DB_PATH", tmp_path / "billing-engine-golden.sqlite3")
    monkeypatch.setattr(billing, "MAX_EXTRA", GO_FIRST_MAX_EXTRA)
    generator = _load_generator()
    committed = generator.OUT.read_bytes()
    assert generator.render().encode("utf-8") == committed
    assert committed.count(b'"name"') >= 100
