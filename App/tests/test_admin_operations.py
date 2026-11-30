"""WP10: the admin Operations page is admin only and never shows a guest.

The page reads filings, calendars, jobs, mail and alerts across every
workspace. The rendered HTML is checked against the demo seed's guest
surnames and document numbers, with every seeded guest pushed into a failed
filing state so the filings section really lists their stays.
"""
from __future__ import annotations

from datetime import datetime, timedelta, timezone

import pytest
from fastapi.testclient import TestClient

from app import admin_ops, alerts, auth, config, db, demo, reporting, scheduler
from app.main import app
from tests.conftest import login_as

PREFIX = "wp10-ops-"


def _cleanup() -> None:
    for row in db.query("SELECT id FROM user_account WHERE username LIKE ?", (PREFIX + "%",)):
        demo.clear(row["id"])
        db.execute("DELETE FROM alert WHERE owner_user_id = ?", (row["id"],))
        db.execute("DELETE FROM audit WHERE owner_user_id = ?", (row["id"],))
        db.execute("DELETE FROM legal_acceptance WHERE user_account_id = ?", (row["id"],))
        db.execute("DELETE FROM user_account WHERE id = ?", (row["id"],))
    db.execute("DELETE FROM email_outbox WHERE idempotency_key LIKE ?", (PREFIX + "%",))
    db.execute("DELETE FROM settings WHERE key LIKE ?", (scheduler.JOB_LAST_OK_PREFIX + "%",))
    db.execute("DELETE FROM alert WHERE dedupe_key LIKE 'job_failed:%'")


@pytest.fixture(autouse=True)
def _database():
    db.init_db()
    _cleanup()
    yield
    _cleanup()


def _account(name: str, role: str) -> int:
    return auth.create_account(str(PREFIX + name) + "@example.test", name.title(), role=role, username=PREFIX + name)


def _login(name: str) -> TestClient:
    client = TestClient(app)
    response = login_as(client, PREFIX + name, url="/login?lang=en", follow_redirects=False)
    assert response.status_code == 303, response.text
    return client


def test_a_host_cannot_open_the_operations_page():
    _account("host", "host")
    client = _login("host")
    assert client.get("/admin/operations", follow_redirects=False).status_code == 403


def test_signed_out_visitor_is_sent_to_login():
    _account("admin", "admin")
    response = TestClient(app).get("/admin/operations", follow_redirects=False)
    assert response.status_code == 303
    assert response.headers["location"].startswith("/login")


def test_admin_sees_every_section_and_no_guest_identity(monkeypatch):
    monkeypatch.setattr(config, "UBYPORT_ENV", "mock")
    host_id = _account("seeded", "host")
    _account("admin", "admin")
    assert demo.seed(host_id)
    guests = db.query(
        "SELECT g.id, g.surname, g.doc_number_enc, g.doc_number FROM guest g "
        "JOIN reservation r ON r.id = g.reservation_id "
        "JOIN apartment a ON a.id = r.apartment_id WHERE a.owner_user_id = ?",
        (host_id,),
    )
    assert guests, "the demo seed should create guests"
    identities = set()
    for index, guest in enumerate(guests):
        row = db.query_one("SELECT * FROM guest WHERE id = ?", (guest["id"],))
        for value in (row["surname"], row["doc_number"], row["first_name"]):
            if value and len(value) > 3:
                identities.add(value)
        state = reporting.BLOCKED if index % 2 else reporting.ERROR
        db.execute(
            "UPDATE guest SET submit_state = ?, submit_attempts = ? WHERE id = ?",
            (state, index % 4, guest["id"]),
        )
    assert "P1234567" in identities

    client = _login("admin")
    response = client.get("/admin/operations?lang=en")
    assert response.status_code == 200
    html = response.text
    for section in ("ops-filings", "ops-feeds", "ops-jobs", "ops-mail", "ops-alerts"):
        assert f'id="{section}"' in html
    assert demo.DEMO_APARTMENT in html  # the filings list names the property
    assert "ops." not in html  # every label resolved from the catalogue
    for value in identities:
        assert value not in html, value
    # And the Czech page reads its own catalogue.
    czech = client.get("/admin/operations?lang=cs").text
    assert "Hlášení vyžadující pozornost" in czech


def test_alert_kinds_read_in_plain_words_with_the_raw_code_kept(monkeypatch):
    _account("admin", "admin")
    db.execute("DELETE FROM alert WHERE dedupe_key LIKE 'wp10-ops-%'")
    for kind in ("headcount_mismatch", "unmapped_kind_zz"):
        alerts.raise_alert("warning", kind, "x", dedupe_key=f"wp10-ops-{kind}")
    try:
        client = _login("admin")
        english = client.get("/admin/operations?lang=en").text
        assert "Guest forms missing" in english
        assert "<code" in english and "headcount_mismatch" in english  # raw code stays
        assert "unmapped_kind_zz" in english  # no label: the code is all there is
        assert "ops.alert_kind" not in english
        assert "Chybí formuláře hostů" in client.get("/admin/operations?lang=cs").text
    finally:
        db.execute("DELETE FROM alert WHERE dedupe_key LIKE 'wp10-ops-%'")


def test_filings_are_one_row_per_stay_with_the_worst_state():
    host_id = _account("filings", "host")
    now = db.utcnow()
    apartment_id = db.insert(
        "apartment",
        {"internal_name": "Ops Flat", "owner_user_id": host_id, "created_at": now},
    )
    reservation_id = db.insert(
        "reservation",
        {
            "apartment_id": apartment_id, "uid": "wp10-ops-1", "date_from": "2026-01-01",
            "date_to": "2026-01-03", "created_at": now, "updated_at": now,
        },
    )
    submission_id = db.insert(
        "submission",
        {"apartment_id": apartment_id, "created_at": now, "state": "outcome_unknown"},
    )
    for state, sub in (("error", None), ("pending", submission_id)):
        db.insert(
            "guest",
            {
                "reservation_id": reservation_id, "surname": "Hidden", "submit_state": state,
                "submission_id": sub, "created_at": now, "updated_at": now,
            },
        )
    result = admin_ops.filings_needing_attention()
    mine = [row for row in result["rows"] if row["stay_id"] == reservation_id]
    assert len(mine) == 1
    assert mine[0]["state"] == "outcome_unknown"
    assert mine[0]["workspace"] == PREFIX + "filings"
    assert "Hidden" not in repr(result)
    db.execute("DELETE FROM guest WHERE reservation_id = ?", (reservation_id,))
    db.execute("DELETE FROM submission WHERE id = ?", (submission_id,))
    db.execute("DELETE FROM reservation WHERE id = ?", (reservation_id,))
    db.execute("DELETE FROM apartment WHERE id = ?", (apartment_id,))


def test_job_ok_records_the_last_success_and_late_jobs_show():
    scheduler._job_ok("mail")
    stored = db.get_setting(scheduler.JOB_LAST_OK_PREFIX + "mail")
    assert stored and admin_ops.age_minutes(stored) == 0
    old = (datetime.now(timezone.utc) - timedelta(minutes=30)).replace(microsecond=0).isoformat()
    db.set_setting(scheduler.JOB_LAST_OK_PREFIX + "mail", old)
    rows = {row["job_id"]: row for row in admin_ops.job_health()["rows"]}
    assert rows["mail"]["late"] is True  # 30 min > 2 x 5 min + 15 min write window
    assert rows["ical"]["late"] is True  # never recorded
    scheduler._job_ok("ical")
    rows = {row["job_id"]: row for row in admin_ops.job_health()["rows"]}
    assert rows["ical"]["late"] is False


def test_failed_mail_is_listed_without_the_recipient():
    now = db.utcnow()
    db.insert(
        "email_outbox",
        {
            "idempotency_key": PREFIX + "mail", "kind": "submission_problem",
            "to_email": "secret.recipient@example.test", "subject": "x", "payload": "{}",
            "state": "failed", "attempts": 8, "next_attempt_at": now,
            "created_at": now, "updated_at": now,
        },
    )
    result = admin_ops.mail_problems()
    assert any(row["kind"] == "submission_problem" and row["attempts"] == 8 for row in result["rows"])
    assert "secret.recipient" not in repr(result)


def test_a_quiet_feed_checked_recently_is_not_stale():
    """WP15: an unchanged calendar keeps an old last_sync_at; last_checked_at counts."""
    host_id = _account("feeds", "host")
    assert demo.seed(host_id)
    feeds = db.query(
        "SELECT f.id FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id "
        "WHERE a.owner_user_id = ?",
        (host_id,),
    )
    assert len(feeds) >= 1, "the demo seed should create a calendar feed"
    now = datetime.now(timezone.utc)
    old = (now - timedelta(hours=admin_ops.FEED_STALE_HOURS + 2)).replace(microsecond=0).isoformat()
    recent = (now - timedelta(minutes=10)).replace(microsecond=0).isoformat()
    feed_id = feeds[0]["id"]
    db.execute(
        "UPDATE ical_feed SET active = 1, last_status = 'ok', last_sync_at = ?, "
        "last_checked_at = ? WHERE id = ?",
        (old, recent, feed_id),
    )
    listed = {row["feed_id"] for row in admin_ops.feeds_needing_attention(limit=500)["rows"]}
    assert feed_id not in listed

    db.execute("UPDATE ical_feed SET last_checked_at = ? WHERE id = ?", (old, feed_id))
    rows = admin_ops.feeds_needing_attention(limit=500)["rows"]
    stale = [row for row in rows if row["feed_id"] == feed_id]
    assert stale and stale[0]["age_minutes"] >= admin_ops.FEED_STALE_HOURS * 60

    # Not yet checked since WP15: last_sync_at still decides.
    db.execute(
        "UPDATE ical_feed SET last_checked_at = NULL, last_sync_at = ? WHERE id = ?",
        (recent, feed_id),
    )
    listed = {row["feed_id"] for row in admin_ops.feeds_needing_attention(limit=500)["rows"]}
    assert feed_id not in listed


def test_a_never_checked_feed_is_listed_before_stale_ones():
    """Task 1172: NULL sorts first on SQLite and last on PostgreSQL; the list must put it first on both."""
    host_id = _account("feedsnull", "host")
    assert demo.seed(host_id)
    apartment = db.query_one(
        "SELECT id FROM apartment WHERE owner_user_id = ? ORDER BY id", (host_id,)
    )["id"]
    now = datetime.now(timezone.utc)
    old = (now - timedelta(hours=admin_ops.FEED_STALE_HOURS + 2)).replace(microsecond=0).isoformat()
    db.execute("UPDATE ical_feed SET active = 0 WHERE apartment_id IN "
               "(SELECT id FROM apartment WHERE owner_user_id = ?)", (host_id,))
    ids = []
    for index in range(3):
        ids.append(db.insert("ical_feed", {
            "apartment_id": apartment, "url": f"https://example.test/stale{index}.ics", "active": 1,
            "created_at": old, "last_status": "ok", "last_sync_at": old, "last_checked_at": old,
        }))
    never = db.insert("ical_feed", {
        "apartment_id": apartment, "url": "https://example.test/never.ics", "active": 1,
        "created_at": old,
    })
    rows = admin_ops.feeds_needing_attention(limit=1)["rows"]
    assert [row["feed_id"] for row in rows] == [never]  # fails on PostgreSQL with the old ORDER BY


ALERT_PREFIX = "B1800-"


def _drill_alert(kind, level, message, created, reservation_id=None):
    db.execute(
        "INSERT INTO alert (level, kind, message, reservation_id, created_at) VALUES (?, ?, ?, ?, ?)",
        (level, kind, ALERT_PREFIX + message, reservation_id, created),
    )


@pytest.fixture
def _drill_rows():
    db.execute("DELETE FROM alert WHERE message LIKE ?", (ALERT_PREFIX + "%",))
    yield
    db.execute("DELETE FROM alert WHERE message LIKE ?", (ALERT_PREFIX + "%",))


def test_drill_down_lists_oldest_first_with_filters_and_removed_stay(_drill_rows):
    _drill_alert("deadline_at_risk", "critical", "newer", "2026-11-02T10:00:00+00:00")
    _drill_alert("deadline_at_risk", "critical", "older", "2026-11-01T10:00:00+00:00")
    _drill_alert("feed_error", "warning", "other", "2026-11-01T09:00:00+00:00")
    _drill_alert("deadline_at_risk", "critical", "gone", "2026-11-03T10:00:00+00:00", reservation_id=987654)
    now = datetime(2026, 11, 16, 12, 0, tzinfo=timezone.utc)

    got = admin_ops.open_alert_details(kind="deadline_at_risk", level="critical", now=now)
    ours = [r for r in got["rows"] if r["message"].startswith(ALERT_PREFIX)]
    assert [r["message"] for r in ours] == [ALERT_PREFIX + "older", ALERT_PREFIX + "newer", ALERT_PREFIX + "gone"]
    assert not any(r["kind"] == "feed_error" for r in got["rows"])
    older, gone = ours[0], ours[2]
    assert older["has_stay"] is False and older["stay_removed"] is False
    assert gone["has_stay"] is True and gone["stay_removed"] is True
    assert older["age_minutes"] == 15 * 24 * 60 + 2 * 60  # 1 Nov 10:00 to 16 Nov 12:00

    other = admin_ops.open_alert_details(level="warning", now=now)
    assert any(r["message"] == ALERT_PREFIX + "other" for r in other["rows"])
    assert not any(r["message"].startswith(ALERT_PREFIX + "newer") for r in other["rows"])
    kinds = {item["kind"]: item["count"] for item in other["kinds"]}
    assert kinds.get("deadline_at_risk", 0) >= 3


def test_drill_down_is_admin_only(_drill_rows):
    _account(PREFIX + "drill-host", "host")
    host = _login(PREFIX + "drill-host")
    assert host.get("/admin/operations/alerts").status_code == 403

    _account(PREFIX + "drill-admin", "admin")
    admin = _login(PREFIX + "drill-admin")
    resp = admin.get("/admin/operations/alerts?kind=no_such_kind&level=critical")
    assert resp.status_code == 200
    assert "Nothing here." in resp.text or "Nic tu není." in resp.text


def test_drill_down_error_level_uses_action_badge(_drill_rows):
    _drill_alert("deadline_at_risk", "critical", "crit", "2026-11-01T10:00:00+00:00")
    _drill_alert("job_failed", "error", "err", "2026-11-01T11:00:00+00:00")
    _drill_alert("feed_error", "warning", "warn", "2026-11-01T12:00:00+00:00")
    _drill_alert("other_info", "info", "inf", "2026-11-01T13:00:00+00:00")

    _account("drill-badge", "admin")
    admin = _login("drill-badge")
    resp = admin.get("/admin/operations/alerts?lang=en")
    assert resp.status_code == 200
    assert '<span class="ui-badge ui-badge-action">critical</span>' in resp.text
    assert '<span class="ui-badge ui-badge-action">error</span>' in resp.text
    assert '<span class="ui-badge ui-badge-attention">warning</span>' in resp.text
    assert '<span class="ui-badge ui-badge-neutral">info</span>' in resp.text


def test_stripe_sweep_excluded_from_job_intervals_when_payments_hidden_or_retired(monkeypatch):
    monkeypatch.setattr(config, "PAYMENTS_HIDDEN", False)
    monkeypatch.setattr(config, "PAYMENTS_RETIRED", False)
    assert "stripe_sweep" in scheduler.job_intervals()

    for attr in ("PAYMENTS_HIDDEN", "PAYMENTS_RETIRED"):
        monkeypatch.setattr(config, "PAYMENTS_HIDDEN", attr == "PAYMENTS_HIDDEN")
        monkeypatch.setattr(config, "PAYMENTS_RETIRED", attr == "PAYMENTS_RETIRED")
        assert "stripe_sweep" not in scheduler.job_intervals()
        rows = {row["job_id"]: row for row in admin_ops.job_health()["rows"]}
        assert "stripe_sweep" not in rows
