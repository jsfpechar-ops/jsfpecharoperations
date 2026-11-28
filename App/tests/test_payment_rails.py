"""Briefs 0435/0436: card rail (Payment Links) and QR rail (SPAYD page, mail).

The Stripe client is faked (no network); the SPAYD/QR helpers are the real
local code. The mail kind is real, enqueued into email_outbox.
"""
from __future__ import annotations

from datetime import date
from typing import Any, Dict, List
import threading
import time

import pytest
from fastapi.testclient import TestClient

from app import auth, config, db, payment_links, payment_request, stripe_connect
from app.main import app
from tests.conftest import login_as

OWNER = "railshost"
SECRET_IBAN = "CZ6508000000001932000283"


def _cleanup():
    row = db.query_one("SELECT id FROM user_account WHERE username = ?", (OWNER,))
    if not row:
        return
    oid = row["id"]
    db.execute("DELETE FROM payment_request WHERE owner_user_id = ?", (oid,))
    db.execute("DELETE FROM stripe_account WHERE owner_user_id = ?", (oid,))
    db.execute("DELETE FROM legal_entity WHERE owner_user_id = ?", (oid,))
    db.execute("DELETE FROM email_outbox WHERE owner_user_id = ?", (oid,))
    db.execute("DELETE FROM stripe_webhook_event", ())
    db.execute("DELETE FROM audit WHERE owner_user_id = ?", (oid,))
    db.execute("DELETE FROM user_account WHERE id = ?", (oid,))


@pytest.fixture
def owner():
    db.init_db()
    _cleanup()
    auth.create_account(f"{OWNER}@example.test", "Rails Host", username=OWNER)
    oid = db.query_one("SELECT id FROM user_account WHERE username = ?", (OWNER,))["id"]
    db.insert("legal_entity", {"owner_user_id": oid, "name": "Rails s.r.o.",
                               "iban": SECRET_IBAN,
                               "contact_email": f"{OWNER}@example.test",
                               "created_at": db.utcnow()})
    try:
        yield oid
    finally:
        _cleanup()


@pytest.fixture
def stripe_env(monkeypatch):
    monkeypatch.setattr(config, "STRIPE_MODE", "test")
    monkeypatch.setattr(config, "STRIPE_SECRET_KEY", "sk_test_local")
    monkeypatch.setattr(config, "STRIPE_MONTHLY_API_CALLS", 100)


@pytest.fixture
def client(owner):
    client = TestClient(app)
    response = login_as(client, OWNER, url="/login?lang=en", follow_redirects=False)
    assert response.status_code == 303, response.text
    return client


class _FakePaymentLink:
    """Strict SDK-16 shape: params dict, connected account in options (0622)."""

    def __init__(self) -> None:
        self.created: List[Dict[str, Any]] = []
        self.options: List[Dict[str, Any]] = []
        self.retrieved: List[str] = []
        self.active = True

    def create(self, params=None, options=None):
        assert params is not None, "payment_links.create must pass params="
        assert "stripe_account" not in params, "stripe_account belongs in options="
        assert options and options.get("stripe_account"), "connected account missing"
        self.created.append(params)
        self.options.append(options)
        return {"id": "plink_test_1", "url": "https://buy.stripe.com/test_1"}

    def retrieve(self, link_id, options=None):
        assert options and options.get("stripe_account"), "connected account missing"
        self.retrieved.append(link_id)
        return {"id": link_id, "url": "https://buy.stripe.com/test_1", "active": self.active}


@pytest.fixture
def fake_link(monkeypatch, stripe_env):
    link = _FakePaymentLink()

    class _V1:
        payment_links = link

    class _Client:
        v1 = _V1()

    monkeypatch.setattr(stripe_connect, "_client", lambda: _Client())
    return link


def _complete_account(oid: int):
    db.execute("DELETE FROM stripe_account WHERE owner_user_id = ?", (oid,))
    now = db.utcnow()
    db.insert(
        "stripe_account",
        {
            "owner_user_id": oid,
            "stripe_account_id": "acct_rails",
            "mode": config.STRIPE_MODE,
            "onboarding_state": "complete",
            "charges_enabled": 1,
            "payouts_enabled": 1,
            "created_at": now,
            "updated_at": now,
        },
    )


def _draft(oid: int, *, rail: str, email: str = "guest@example.test") -> int:
    return payment_request.create(
        oid, reason="cleaning", amount_czk=800, rail=rail,
        expires_at="2026-11-27", guest_email=email,
    )


# --- card rail (0435) ----------------------------------------------------------


def test_send_creates_payment_link_on_connected_account(owner, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    url = payment_links.send(rid)
    assert url == "https://buy.stripe.com/test_1"
    params = fake_link.created[0]
    item = params["line_items"][0]
    assert item["price_data"]["currency"] == "czk"
    assert item["price_data"]["unit_amount"] == 80000
    assert fake_link.options[0] == {"stripe_account": "acct_rails"}
    assert params["restrictions"] == {"completed_sessions": {"limit": 1}}
    assert params["metadata"] == {"payment_request_id": str(rid)}
    assert item["price_data"]["product_data"]["name"] == f"Úklid (žádost č. {rid})"
    row = payment_request.get(rid)
    assert row["stripe_payment_link_id"] == "plink_test_1"


def test_resend_reuses_the_active_link(owner, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    first = payment_links.send(rid)
    second = payment_links.send(rid)
    assert first == second
    assert len(fake_link.created) == 1
    assert fake_link.retrieved == ["plink_test_1"]


def test_overlapping_send_creates_only_one_stripe_link(owner, fake_link):
    """Two Send clicks at once must not mint two live Stripe links."""
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    hold = threading.Event()
    in_create = threading.Event()
    original = fake_link.create

    def gated_create(*args, **kwargs):
        in_create.set()
        assert hold.wait(2), "test gate was not released"
        return original(*args, **kwargs)

    fake_link.create = gated_create
    results: list = [None, None]
    errors: list = [None, None]

    def run(index: int) -> None:
        try:
            results[index] = payment_links.send(rid)
        except Exception as exc:
            errors[index] = exc

    first = threading.Thread(target=run, args=(0,))
    second = threading.Thread(target=run, args=(1,))
    first.start()
    assert in_create.wait(2), "first send never reached Stripe create"
    second.start()
    time.sleep(0.2)
    hold.set()
    first.join(5)
    second.join(5)
    assert errors == [None, None]
    assert results[0] == results[1] == "https://buy.stripe.com/test_1"
    assert len(fake_link.created) == 1
    row = payment_request.get(rid)
    assert row["stripe_payment_link_id"] == "plink_test_1"


def test_resend_creates_new_link_when_old_inactive(owner, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    payment_links.send(rid)
    fake_link.active = False
    payment_links.send(rid)
    assert len(fake_link.created) == 2


def test_send_refused_without_complete_account(owner, stripe_env):
    rid = _draft(owner, rail="card")
    assert payment_links.send(rid) is None


def test_webhook_paid_flips_request(owner, stripe_env, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    payment_links.send(rid)
    event = {
        "id": "evt_rail_1",
        "type": "checkout.session.completed",
        "data": {"object": {"payment_link": "plink_test_1", "payment_status": "paid"}},
    }
    stripe_connect.process_event(event)
    assert payment_request.get(rid)["status"] == "paid"
    # Replay: dedupe table blocks the second run.
    stripe_connect.process_event(event)
    row = db.query_one("SELECT id FROM stripe_webhook_event WHERE event_id = ?", ("evt_rail_1",))
    assert row is not None


def test_webhook_unpaid_checkout_does_not_flip(owner, stripe_env, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    payment_links.send(rid)
    stripe_connect.process_event({
        "id": "evt_rail_unpaid",
        "type": "checkout.session.completed",
        "data": {"object": {"payment_link": "plink_test_1", "payment_status": "unpaid"}},
    })
    assert payment_request.get(rid)["status"] == "draft"


def test_route_send_mails_the_link_once(owner, client, stripe_env, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    response = client.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    assert response.status_code == 303
    rows = db.query(
        "SELECT * FROM email_outbox WHERE idempotency_key LIKE ?",
        (f"payment_request:{rid}:sent%",),
    )
    assert len(rows) == 1
    assert "buy.stripe.com" in rows[0]["payload"]
    assert payment_request.get(rid)["status"] == "sent"
    client.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    rows = db.query(
        "SELECT * FROM email_outbox WHERE idempotency_key LIKE ?",
        (f"payment_request:{rid}:sent%",),
    )
    assert len(rows) == 2  # the resend is a new mail, still one link


def test_route_send_refused_without_email(owner, client, stripe_env):
    rid = _draft(owner, rail="card", email="")
    response = client.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    assert response.status_code == 303
    assert "err=" in response.headers["location"]
    assert payment_request.get(rid)["status"] == "draft"


def test_route_send_refused_when_not_ready(owner, client, stripe_env):
    rid = _draft(owner, rail="card")
    response = client.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    assert "err=" in response.headers["location"]


# --- QR rail (0436) --------------------------------------------------------------


def test_qr_request_gets_variable_symbol(owner):
    rid = _draft(owner, rail="qr")
    row = payment_request.get(rid)
    assert row["variable_symbol"] == f"{rid:010d}"


def test_qr_page_renders_disclosure_and_png(owner, client):
    rid = _draft(owner, rail="qr")
    response = client.get(f"/payments/qr/{rid}")
    assert response.status_code == 200
    assert "no card protection" in response.text
    png = client.get(f"/payments/qr/{rid}.png")
    assert png.status_code == 200
    assert png.headers["content-type"] == "image/png"


def test_qr_page_refused_for_card_rail(owner, client):
    rid = _draft(owner, rail="card")
    response = client.get(f"/payments/qr/{rid}", follow_redirects=False)
    assert response.status_code == 303


def test_qr_send_mails_page_link(owner, client):
    rid = _draft(owner, rail="qr")
    response = client.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    assert response.status_code == 303
    rows = db.query(
        "SELECT * FROM email_outbox WHERE idempotency_key LIKE ?",
        (f"payment_request:{rid}:sent%",),
    )
    assert len(rows) == 1
    token = payment_request.guest_token(payment_request.get(rid))
    assert f"/pay/{rid}/{token}" in rows[0]["payload"]
    assert "https://" in rows[0]["payload"] or "http://" in rows[0]["payload"]
    assert payment_request.get(rid)["status"] == "sent"


def test_foreign_owner_cannot_send(owner, client, stripe_env):
    rid = _draft(owner, rail="card")
    other = TestClient(app)
    response = other.post(f"/payments/requests/{rid}/send", follow_redirects=False)
    assert response.status_code == 303
    assert "/login" in response.headers["location"]


# --- share link without e-mail (0761) -----------------------------------------


def test_get_link_without_email_opens_share_page(owner, client, stripe_env, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card", email="")
    response = client.post(f"/payments/requests/{rid}/link", follow_redirects=False)
    assert response.status_code == 303
    assert response.headers["location"] == f"/payments/requests/{rid}/share"
    assert payment_request.get(rid)["status"] == "sent"
    page = client.get(f"/payments/requests/{rid}/share")
    assert page.status_code == 200
    assert "https://buy.stripe.com/test_1" in page.text
    assert "https://wa.me/?text=" in page.text
    assert len(fake_link.created) == 1  # the page reused the link


def test_get_link_never_redirects_off_site(owner, client, stripe_env, fake_link):
    _complete_account(owner)
    rid = _draft(owner, rail="card")
    location = client.post(f"/payments/requests/{rid}/link", follow_redirects=False).headers["location"]
    assert location.startswith("/") and not location.startswith("//")


def test_get_link_refused_when_not_ready(owner, client, stripe_env):
    rid = _draft(owner, rail="card")
    response = client.post(f"/payments/requests/{rid}/link", follow_redirects=False)
    assert response.headers["location"].startswith("/payments?err=")
    assert payment_request.get(rid)["status"] == "draft"


def test_share_page_hidden_from_other_owners_and_qr(owner, client, stripe_env, fake_link):
    rid = _draft(owner, rail="qr")
    response = client.post(f"/payments/requests/{rid}/link", follow_redirects=False)
    assert "err=" in response.headers["location"]
    response = client.get(f"/payments/requests/{rid}/share", follow_redirects=False)
    assert "err=" in response.headers["location"]


def test_custom_request_uses_the_description_as_product_name(owner):
    rid = payment_request.create(
        owner, reason="custom", amount_czk=500, rail="card",
        expires_at="2026-11-27", guest_note="Pozdní odjezd",
    )
    assert payment_links.product_name(payment_request.get(rid)) == f"Pozdní odjezd (žádost č. {rid})"


def test_custom_product_name_collapses_whitespace(owner):
    rid = payment_request.create(
        owner, reason="custom", amount_czk=500, rail="card",
        expires_at="2026-11-27", guest_note="  Extra   clean  ",
    )
    assert payment_links.product_name(payment_request.get(rid)) == f"Extra clean (žádost č. {rid})"


def test_guest_qr_page_rejects_cancelled_request(owner):
    rid = _draft(owner, rail="qr")
    token = payment_request.guest_token(payment_request.get(rid))
    payment_request.set_status(rid, "cancelled", today=date(2026, 11, 1))
    anonymous = TestClient(app)
    assert anonymous.get(f"/pay/{rid}/{token}").status_code == 404
    assert anonymous.get(f"/pay/{rid}/{token}.png").status_code == 404


# --- public guest QR page (0763) -----------------------------------------------


def test_guest_qr_page_opens_without_login(owner):
    rid = _draft(owner, rail="qr")
    token = payment_request.guest_token(payment_request.get(rid))
    anonymous = TestClient(app)
    page = anonymous.get(f"/pay/{rid}/{token}")
    assert page.status_code == 200
    row = payment_request.get(rid)
    assert str(row["variable_symbol"]) in page.text and str(row["amount_czk"]) in page.text
    assert f"/pay/{rid}/{token}.png" in page.text
    png = anonymous.get(f"/pay/{rid}/{token}.png")
    assert png.status_code == 200 and png.headers["content-type"] == "image/png"


def test_guest_qr_page_rejects_wrong_token_and_card(owner):
    anonymous = TestClient(app)
    rid = _draft(owner, rail="qr")
    assert anonymous.get(f"/pay/{rid}/{'0' * 32}").status_code == 404
    card = _draft(owner, rail="card")
    token = payment_request.guest_token(payment_request.get(card))
    assert anonymous.get(f"/pay/{card}/{token}").status_code == 404


def test_host_preview_still_needs_login(owner):
    rid = _draft(owner, rail="qr")
    response = TestClient(app).get(f"/payments/qr/{rid}", follow_redirects=False)
    assert response.status_code == 303


# --- 1068a: no Bank QR without a bank account; errors link to the fix ---------


def _drop_account(oid: int) -> None:
    db.execute("UPDATE legal_entity SET iban = NULL, bank_account = NULL WHERE owner_user_id = ?", (oid,))


def _post_qr(client):
    return client.post(
        "/payments/requests/new",
        data={"reason": "repair", "amount_czk": "1500", "rail": "qr"},
        follow_redirects=False,
    )


def test_qr_create_refused_without_bank_account(owner, client):
    _drop_account(owner)
    response = _post_qr(client)
    assert response.status_code == 303
    location = response.headers["location"]
    assert location.startswith("/payments/new?") and "fix=bank" in location
    assert payment_request.for_owner(owner) == []


def test_qr_create_allowed_with_bank_account(owner, client):
    response = _post_qr(client)
    assert response.status_code == 303
    assert "fix=" not in response.headers["location"]
    rows = payment_request.for_owner(owner)
    assert len(rows) == 1 and rows[0]["rail"] == "qr"


def test_new_form_disables_qr_without_bank_account(owner, client):
    _drop_account(owner)
    page = client.get("/payments/new")
    assert page.status_code == 200
    assert 'value="qr" disabled' in page.text
    assert "Add bank account (1 min)" in page.text
    assert 'href="/entities"' in page.text


def test_new_form_keeps_qr_with_bank_account(owner, client):
    page = client.get("/payments/new")
    assert page.status_code == 200
    assert 'value="qr" disabled' not in page.text
    assert "Add bank account (1 min)" not in page.text


def test_qr_pngs_say_no_account_in_plain_text(owner, client):
    rid = _draft(owner, rail="qr")
    token = payment_request.guest_token(payment_request.get(rid))
    _drop_account(owner)
    for response in (client.get(f"/payments/qr/{rid}.png"), TestClient(app).get(f"/pay/{rid}/{token}.png")):
        assert response.status_code == 404
        assert response.headers["content-type"].startswith("text/plain")
        assert response.text == payment_request.NO_ACCOUNT_BODY


def test_qr_png_wrong_rail_stays_empty_404(owner, client):
    card = _draft(owner, rail="card")
    response = client.get(f"/payments/qr/{card}.png")
    assert response.status_code == 404
    assert response.content == b""


def test_guest_qr_page_without_account_explains_in_language(owner):
    from app import i18n

    rid = _draft(owner, rail="qr")
    token = payment_request.guest_token(payment_request.get(rid))
    _drop_account(owner)
    for lang in ("en", "cs", "de", "es", "fr", "uk"):
        page = TestClient(app).get(f"/pay/{rid}/{token}?lang={lang}")
        assert page.status_code == 200
        text = i18n.translator(lang)("pay_no_account")
        assert text and text in page.text.replace("&#39;", "'"), lang
        assert "<img" not in page.text
        body = page.text.split("<body", 1)[-1]
        assert "paid" not in body.lower()


def test_flash_fix_link_allowlisted(owner, client):
    plain = client.get("/payments?err=x").text.count('href="/entities"')
    fixed = client.get("/payments?err=x&fix=bank").text
    assert fixed.count('href="/entities"') == plain + 1
    assert "Add bank account (1 min)" in fixed
    evil = client.get("/payments?err=x&fix=evil").text
    assert evil.count('href="/entities"') == plain


def test_paylink_webhook_recovers_when_expire_sweep_races_sent_to_expired(owner, monkeypatch):
    from datetime import date, timedelta

    monkeypatch.setattr(config, "STRIPE_MODE", "test")

    rid = _draft(owner, rail="card")
    db.execute(
        "UPDATE payment_request SET status = 'sent', stripe_payment_link_id = ?,"
        " expires_at = ? WHERE id = ?",
        ("plink_race_1", (date.today() - timedelta(days=1)).isoformat(), rid),
    )

    real_mark_paid = payment_request.mark_paid
    raced = {"done": False}

    def racing_mark_paid(request_id: int, *, today: date, via: str) -> bool:
        if not raced["done"]:
            raced["done"] = True
            # Simulate expire_sweep moving sent -> expired right before mark_paid's UPDATE.
            payment_request.expire_sweep(date.today())
            return False
        return real_mark_paid(request_id, today=today, via=via)

    monkeypatch.setattr(payment_request, "mark_paid", racing_mark_paid)
    stripe_connect.process_event({
        "id": "evt_plink_race_1",
        "type": "checkout.session.completed",
        "data": {"object": {"payment_status": "paid", "payment_link": "plink_race_1"}},
    })
    assert payment_request.get(rid)["status"] == "paid"
    assert db.query_one(
        "SELECT 1 FROM stripe_webhook_event WHERE event_id = ?", ("evt_plink_race_1",)
    ) is not None
    db.execute("DELETE FROM stripe_webhook_event WHERE event_id = ?", ("evt_plink_race_1",))


def test_paylink_webhook_raises_when_mark_paid_fails_so_stripe_retries(owner, monkeypatch):
    monkeypatch.setattr(config, "STRIPE_MODE", "test")
    rid = _draft(owner, rail="card")
    db.execute(
        "UPDATE payment_request SET status = 'sent', stripe_payment_link_id = ? WHERE id = ?",
        ("plink_fail_1", rid),
    )
    monkeypatch.setattr(payment_request, "mark_paid", lambda *a, **kw: False)
    with pytest.raises(RuntimeError, match="changed while the webhook ran"):
        stripe_connect.process_event({
            "id": "evt_plink_fail_1",
            "type": "checkout.session.completed",
            "data": {"object": {"payment_status": "paid", "payment_link": "plink_fail_1"}},
        })
    assert payment_request.get(rid)["status"] == "sent"
    assert db.query_one(
        "SELECT 1 FROM stripe_webhook_event WHERE event_id = ?", ("evt_plink_fail_1",)
    ) is None
