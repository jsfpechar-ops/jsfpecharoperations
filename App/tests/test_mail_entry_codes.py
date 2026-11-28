"""Python mail.drain expands {{entry_code_1..3}} like Go outbox_markers."""

from __future__ import annotations

import html

import pytest

from app import db, mail


def test_delivery_body_expands_entry_codes_and_escapes_html(monkeypatch):
    monkeypatch.setattr(db, "decrypt_field", lambda token: {"enc1": "Gate99", "enc2": "<b>2</b>"}[token])
    payload = {
        "text": "Gate {{entry_code_1}} and {{entry_code_2}}",
        "html": "<p>{{entry_code_1}} {{entry_code_2}}</p>",
        "entry_code_enc_1": "enc1",
        "entry_code_enc_2": "enc2",
        "lang": "en",
    }
    assert mail.delivery_body(payload) == "Gate Gate99 and <b>2</b>"
    assert mail.delivery_html(payload) == f"<p>Gate99 {html.escape('<b>2</b>')}</p>"
    assert "{{entry_code_1}}" not in mail.delivery_body(payload)


def test_delivery_body_missing_entry_secret_fails(monkeypatch):
    payload = {"text": "Code {{entry_code_1}}", "lang": "en"}
    with pytest.raises(db.DecryptionError):
        mail.delivery_body(payload)