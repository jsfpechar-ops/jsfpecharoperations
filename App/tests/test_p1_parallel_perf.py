import io
import json
import threading
import time
from types import SimpleNamespace

import pytest
from fastapi.testclient import TestClient
from PIL import Image

from app import auth, config, db, icalsync, property_page, ttlock
from app.main import app
from app.routes import admin as admin_routes
from tests.conftest import login_as


def _jpeg_bytes(color=(10, 20, 30)) -> bytes:
    buf = io.BytesIO()
    Image.new("RGB", (64, 64), color).save(buf, format="JPEG")
    return buf.getvalue()


@pytest.fixture
def isolated_owner(tmp_path, monkeypatch):
    db.init_db()
    username = f"p1_perf_{time.time_ns()}"
    owner_id = auth.create_account(f"{username}@example.test", username, username=username)
    apt_id = db.insert(
        "apartment",
        {
            "internal_name": "P1 Perf Flat",
            "owner_user_id": owner_id,
            "permalink_token": f"p1perf_{time.time_ns()}",
            "permalink_pin": "123456",
            "active": 1,
            "created_at": db.utcnow(),
        },
    )
    yield owner_id, apt_id, username
    db.execute("DELETE FROM ical_feed WHERE apartment_id = ?", (apt_id,))
    db.execute("DELETE FROM property_page WHERE apartment_id = ?", (apt_id,))
    db.execute("DELETE FROM alert WHERE apartment_id = ?", (apt_id,))
    db.execute("DELETE FROM audit WHERE owner_user_id = ?", (owner_id,))
    db.execute("DELETE FROM lock_account WHERE owner_user_id = ?", (owner_id,))
    db.execute("DELETE FROM apartment WHERE id = ?", (apt_id,))
    db.execute("DELETE FROM user_account WHERE id = ?", (owner_id,))


def test_sync_all_runs_feeds_in_parallel_and_isolates_errors(isolated_owner, monkeypatch):
    owner_id, apt_id, _ = isolated_owner
    now = db.utcnow()
    feed_ids = [
        db.insert(
            "ical_feed",
            {
                "apartment_id": apt_id,
                "label": f"Feed {i}",
                "url": f"https://ical.example.test/f{i}.ics",
                "active": 1,
                "created_at": now,
            },
        )
        for i in range(4)
    ]

    barrier = threading.Barrier(3, timeout=3.0)
    thread_ids = set()
    lock = threading.Lock()

    def fake_sync_feed(feed):
        with lock:
            thread_ids.add(threading.get_ident())
        if feed["id"] == feed_ids[0]:
            raise RuntimeError("boom")
        barrier.wait()
        return {"created": 1, "updated": 0, "cancelled": 0, "outcome": "changed"}

    monkeypatch.setattr(icalsync, "sync_feed", fake_sync_feed)
    totals = icalsync.sync_all(apartment_id=apt_id)

    assert totals["feeds"] == 4
    assert totals["errors"] == 1
    assert totals["changed"] == 3
    assert totals["created"] == 3
    assert len(thread_ids) >= 2


def test_sync_owner_if_stale_runs_claimed_feeds_in_parallel(isolated_owner, monkeypatch):
    owner_id, apt_id, _ = isolated_owner
    monkeypatch.setattr(config, "ICAL_OPEN_SYNC_MINUTES", 15)
    now = db.utcnow()
    for i in range(3):
        db.insert(
            "ical_feed",
            {
                "apartment_id": apt_id,
                "label": f"Stale {i}",
                "url": f"https://ical.example.test/stale{i}.ics",
                "active": 1,
                "last_checked_at": None,
                "created_at": now,
            },
        )

    barrier = threading.Barrier(3, timeout=3.0)
    thread_ids = set()
    lock = threading.Lock()

    def fake_sync_feed(feed):
        with lock:
            thread_ids.add(threading.get_ident())
        barrier.wait()
        return {"created": 0, "updated": 0, "cancelled": 0, "outcome": "unchanged"}

    monkeypatch.setattr(icalsync, "sync_feed", fake_sync_feed)
    read = icalsync.sync_owner_if_stale(owner_id)

    assert read == 3
    assert len(thread_ids) >= 2
    # Immediate second call finds everything already claimed.
    assert icalsync.sync_owner_if_stale(owner_id) == 0


def test_download_listing_photos_parallel_preserves_order_and_handles_failures(
    isolated_owner, monkeypatch, tmp_path
):
    _, apt_id, _ = isolated_owner
    monkeypatch.setattr(config, "DATA_DIR", tmp_path)

    urls = [f"https://cdn.example.test/p{i}.jpg" for i in range(6)]
    barrier = threading.Barrier(4, timeout=3.0)
    thread_ids = set()
    lock = threading.Lock()

    def fake_fetch(url: str):
        with lock:
            thread_ids.add(threading.get_ident())
        idx = int(url.rsplit("/p", 1)[1].split(".", 1)[0])
        if idx < 4:
            barrier.wait()
        if idx == 1:
            return None
        return _jpeg_bytes((idx * 20, 10, 10))

    stored_order = []

    def fake_store(content: bytes) -> str:
        img = Image.open(io.BytesIO(content))
        r = img.getpixel((0, 0))[0]
        path = f"/photos/property/test_{r}.jpg"
        with lock:
            stored_order.append(path)
        return path

    monkeypatch.setattr(property_page, "_fetch_photo_bytes", fake_fetch)
    monkeypatch.setattr(property_page, "store_photo", fake_store)
    monkeypatch.setattr(property_page, "MAX_PAGE_PHOTOS", 4)

    count = property_page.download_listing_photos(apt_id, urls)
    assert count == 4
    assert len(thread_ids) >= 2
    saved = json.loads(property_page.page_for(apt_id)["photos_json"])
    assert len(saved) == 4
    # URL 1 failed, so URLs 0, 2, 3, 4 must be saved in original order.
    r_values = [int(p.rsplit("_", 1)[1].split(".", 1)[0]) for p in saved]
    assert r_values[0] < r_values[1] < r_values[2] < r_values[3]


def test_smart_locks_routes_use_run_in_threadpool(isolated_owner, monkeypatch):
    owner_id, _, username = isolated_owner
    monkeypatch.setattr(config, "DOOR_CODES_ENABLED", True)
    monkeypatch.setattr(config, "TTLOCK_CLIENT_ID", "cid")
    monkeypatch.setattr(config, "TTLOCK_CLIENT_SECRET", "csecret")

    threadpool_calls = []
    orig_run_in_threadpool = admin_routes.run_in_threadpool

    async def spy_run_in_threadpool(func, *args, **kwargs):
        threadpool_calls.append(getattr(func, "__name__", repr(func)))
        return await orig_run_in_threadpool(func, *args, **kwargs)

    monkeypatch.setattr(admin_routes, "run_in_threadpool", spy_run_in_threadpool)

    def fake_create(uid):
        return db.insert(
            "lock_account",
            {
                "owner_user_id": uid,
                "username": "u_test",
                "password_enc": "enc",
                "status": "ok",
                "created_at": db.utcnow(),
                "updated_at": db.utcnow(),
            },
        )

    monkeypatch.setattr(ttlock, "create_account", fake_create)
    monkeypatch.setattr(ttlock, "check_locks", lambda aid: ([{"lock_id": "L1", "alias": "Front"}], 0))
    monkeypatch.setattr(ttlock, "delete_account", lambda aid: None)

    client = TestClient(app)
    login_as(client, username, url="/login?lang=en")

    r_setup = client.post("/smart-locks/setup", data={"terms": "1"}, follow_redirects=False)
    assert r_setup.status_code == 303

    r_refresh = client.post("/smart-locks/refresh", data={}, follow_redirects=False)
    assert r_refresh.status_code == 303

    orig_execute = db.execute

    def fake_execute(sql, params=()):
        if "UPDATE apartment SET lock_provider = NULL, updated_at" in sql:
            return 1
        return orig_execute(sql, params)

    monkeypatch.setattr(db, "execute", fake_execute)

    r_remove = client.post("/smart-locks/remove", data={}, follow_redirects=False)
    assert r_remove.status_code == 303

    assert "fake_create" in threadpool_calls
    assert any("lambda" in name for name in threadpool_calls)
    assert len(threadpool_calls) >= 3


def test_entities_ares_rerender_uses_run_in_threadpool(isolated_owner, monkeypatch):
    _, _, username = isolated_owner
    threadpool_calls = []
    orig_run_in_threadpool = admin_routes.run_in_threadpool

    async def spy_run_in_threadpool(func, *args, **kwargs):
        threadpool_calls.append(getattr(func, "__name__", repr(func)))
        return await orig_run_in_threadpool(func, *args, **kwargs)

    monkeypatch.setattr(admin_routes, "run_in_threadpool", spy_run_in_threadpool)
    monkeypatch.setattr(
        admin_routes.invoice_routes,
        "register_lookup",
        lambda uid, lang, ico: ({"name": "Test s.r.o."}, None),
    )

    client = TestClient(app)
    login_as(client, username, url="/login?lang=en")

    resp = client.post(
        "/entities",
        data={"fill_from_register": "1", "ico": "12345678"},
        follow_redirects=False,
    )
    assert resp.status_code == 200
    assert threadpool_calls == ["<lambda>"]
