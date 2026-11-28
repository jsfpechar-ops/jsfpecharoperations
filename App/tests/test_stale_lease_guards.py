"""Unit tests for stale-lease / missing-guard fixes in mail, guide_import, and door_codes."""
from __future__ import annotations

import json
from datetime import datetime, timedelta, timezone

import pytest

from app import billing, db, door_codes, guest_guide_import, mail, ttlock


@pytest.fixture(autouse=True)
def _init_db():
    db.init_db()


def test_mail_deliver_skips_when_row_no_longer_sending(monkeypatch):
    monkeypatch.setattr(mail, "backend_name", lambda: "console")
    oid = mail.enqueue(
        idempotency_key="stale-mail-ok",
        kind="completion",
        to_email="guest@example.test",
        subject="Subj",
        payload={"text": "hi", "html": "<p>hi</p>"},
    )
    assert oid is not None
    try:
        # Row is still 'queued' (simulates stale reset before _deliver settles).
        row = db.query_one("SELECT * FROM email_outbox WHERE id = ?", (oid,))
        assert mail._deliver(row) == "skipped"
        after = db.query_one("SELECT state, provider_id, attempts FROM email_outbox WHERE id = ?", (oid,))
        assert after["state"] == mail.QUEUED
        assert after["provider_id"] is None
        assert after["attempts"] == 0

        # Failure path when another worker already marked the row 'sent'.
        db.execute("UPDATE email_outbox SET state = ?, provider_id = 'other' WHERE id = ?", (mail.SENT, oid))
        monkeypatch.setattr(mail, "_send_console", lambda _r: (_ for _ in ()).throw(RuntimeError("ses timeout")))
        row = dict(row)
        row["attempts"] = 7
        assert mail._deliver(row) == "skipped"
        after2 = db.query_one("SELECT state, provider_id FROM email_outbox WHERE id = ?", (oid,))
        assert after2["state"] == mail.SENT
        assert after2["provider_id"] == "other"
        assert db.query_one("SELECT count(*) AS c FROM alert WHERE dedupe_key = ?", (f"mail_failed:{oid}",))["c"] == 0
    finally:
        db.execute("DELETE FROM alert WHERE dedupe_key = ?", (f"mail_failed:{oid}",))
        db.execute("DELETE FROM email_outbox WHERE id = ?", (oid,))


def test_guide_import_run_one_skips_already_claimed(monkeypatch):
    now = db.utcnow()
    uid = db.insert(
        "user_account",
        {"username": "stale-gi-user", "password_hash": "x", "role": "host", "created_at": now},
    )
    apt_id = db.insert(
        "apartment",
        {"internal_name": "Stale GI Apt", "owner_user_id": uid, "active": 1, "created_at": now},
    )
    gid = db.insert(
        "guide_import",
        {
            "apartment_id": apt_id,
            "source": "booking",
            "url": "https://example.com/prop",
            "status": "running",
            "started_at": now,
            "created_at": now,
        },
    )
    calls = []
    monkeypatch.setattr(guest_guide_import, "_fetch", lambda *a: calls.append(a))
    monkeypatch.setattr(guest_guide_import, "_count_run", lambda: calls.append("count"))
    try:
        row = db.query_one("SELECT * FROM guide_import WHERE id = ?", (gid,))
        guest_guide_import._run_one(row)
        assert calls == []
        assert db.query_one("SELECT status FROM guide_import WHERE id = ?", (gid,))["status"] == "running"
    finally:
        db.execute("DELETE FROM guide_import WHERE id = ?", (gid,))
        db.execute("DELETE FROM apartment WHERE id = ?", (apt_id,))
        db.execute("DELETE FROM user_account WHERE id = ?", (uid,))


def test_door_code_issue_stale_lease_does_not_clobber_or_alert(monkeypatch):
    now = datetime(2026, 12, 1, 10, 0, tzinfo=timezone.utc)
    monkeypatch.setattr(door_codes, "_now", lambda: now)
    monkeypatch.setattr(ttlock, "enabled", lambda: True)
    monkeypatch.setattr(ttlock, "allowed_for", lambda _uid: True)

    uid = db.insert(
        "user_account",
        {"username": "stale-dc-user", "password_hash": "x", "role": "host", "created_at": db.utcnow()},
    )
    acc_id = db.insert(
        "lock_account",
        {
            "owner_user_id": uid,
            "provider": "ttlock",
            "username": "u",
            "password_enc": db.encrypt_field("p"),
            "status": "ok",
            "created_at": db.utcnow(),
            "updated_at": db.utcnow(),
        },
    )
    apt_id = db.insert(
        "apartment",
        {
            "internal_name": "Stale Test Apt",
            "owner_user_id": uid,
            "active": 1,
            "lock_provider": "ttlock",
            "lock_id": "555",
            "checkin_hour": 14,
            "checkout_hour": 10,
            "created_at": db.utcnow(),
        },
    )
    res_id = db.insert(
        "reservation",
        {
            "apartment_id": apt_id,
            "uid": "stale-dc-res-1",
            "date_from": (now + timedelta(days=2)).date().isoformat(),
            "date_to": (now + timedelta(days=5)).date().isoformat(),
            "status": "active",
            "source": "manual",
            "registration_completed_at": db.utcnow(),
            "created_at": db.utcnow(),
            "updated_at": db.utcnow(),
        },
    )
    dc_id = db.insert(
        "door_code",
        {
            "reservation_id": res_id,
            "apartment_id": apt_id,
            "lock_id": "555",
            "state": door_codes.PENDING,
            "attempts": 0,
            "created_at": db.utcnow(),
            "updated_at": db.utcnow(),
        },
    )
    deleted = []
    monkeypatch.setattr(ttlock, "delete_code", lambda _a, _l, cid: deleted.append(cid))
    monkeypatch.setattr(ttlock, "find_code_by_name", lambda *_a, **_kw: None)

    try:
        # 1. Stale recovery moves issuing -> retrying before create_period_code returns.
        def _slow_create(*_a, **_kw):
            db.execute("UPDATE door_code SET state = ?, claimed_at = NULL WHERE id = ?", (door_codes.RETRYING, dc_id))
            return ("654321", "orphan-99")

        monkeypatch.setattr(ttlock, "create_period_code", _slow_create)
        assert door_codes.issue(dc_id) is False
        row = db.query_one("SELECT state, claimed_at FROM door_code WHERE id = ?", (dc_id,))
        assert row["state"] == door_codes.RETRYING
        assert row["claimed_at"] is None
        assert deleted == ["orphan-99"]

        # 2. Permanent failure after stale recovery must not overwrite retrying or raise alert.
        def _slow_fail(*_a, **_kw):
            db.execute("UPDATE door_code SET state = ?, claimed_at = NULL WHERE id = ?", (door_codes.RETRYING, dc_id))
            raise ttlock.TTLockError("no rights", kind="permission", code=-1)

        monkeypatch.setattr(ttlock, "create_period_code", _slow_fail)
        assert door_codes.issue(dc_id) is False
        assert db.query_one("SELECT state FROM door_code WHERE id = ?", (dc_id,))["state"] == door_codes.RETRYING
        assert db.query_one("SELECT count(*) AS c FROM alert WHERE dedupe_key = ?", (f"door_code_failed:{res_id}",))["c"] == 0
    finally:
        db.execute("DELETE FROM alert WHERE apartment_id = ?", (apt_id,))
        db.execute("DELETE FROM door_code WHERE id = ?", (dc_id,))
        db.execute("DELETE FROM reservation WHERE id = ?", (res_id,))
        db.execute("DELETE FROM apartment WHERE id = ?", (apt_id,))
        db.execute("DELETE FROM lock_account WHERE id = ?", (acc_id,))
        db.execute("DELETE FROM user_account WHERE id = ?", (uid,))
