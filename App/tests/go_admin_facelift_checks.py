"""Go admin facelift (PR A + PR B) layout-lint & UX gate browser tests.

Boots the real Go ubyhost-web binary against throwaway PostgreSQL, seeds an
admin, realistic customers, billing data (unpaid/paid invoices, unmatched bank
payment), and operations data (filings, feeds, mail, open alerts), verifies
zero layout-lint findings and zero horizontal overflow at 390/768/1280 px on:
- /admin
- /admin/customers
- /admin/customers/{id}
- /admin/fakturace
- /admin/operations
- /admin/operations/alerts
and saves screenshots when UBYHOST_SHOTS_DIR is set.
"""
from __future__ import annotations

import os
import time
from pathlib import Path

import itsdangerous
import psycopg

from tests.go_web_harness import (
    assert_no_layout_findings,
    lint_go_paths,
)


def _seed_admin_and_customers(db_url: str) -> tuple[int, int, int]:
    """Return (admin_id, active_host_id, no_sub_host_id)."""
    conn = psycopg.connect(db_url)
    try:
        with conn.cursor() as cur:
            cur.execute(
                """INSERT INTO user_account
                   (username, password_hash, role, active, session_version, created_at, email, display_name, email_verified_at, two_factor_prompted_at)
                   VALUES ('admin_facelift', 'x', 'admin', 1, 1, '2026-01-01T00:00:00+00:00',
                           'admin@example.test', 'Console Admin', '2026-01-01T00:00:00+00:00', '2026-01-01T00:00:00+00:00')
                   RETURNING id"""
            )
            admin_id = cur.fetchone()[0]
            for doc, version in (("terms", "t1"), ("privacy", "p1"), ("dpa", "d1")):
                cur.execute(
                    """INSERT INTO legal_acceptance (user_account_id, document, version, accepted_at, method)
                       VALUES (%s, %s, %s, '2026-01-01T00:00:00+00:00', 'backfill')""",
                    (admin_id, doc, version),
                )

            # Active host with full subscription, unpaid & paid invoices, bank payment, property, stay & alerts
            cur.execute(
                """INSERT INTO user_account
                   (username, password_hash, role, active, session_version, created_at, email, display_name, email_verified_at)
                   VALUES ('anna_host', 'x', 'host', 1, 1, '2026-01-10T00:00:00+00:00',
                           'anna@chalupa.example.test', 'Anna Novakova', '2026-01-10T01:00:00+00:00')
                   RETURNING id"""
            )
            active_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO billing_account
                   (owner_user_id, plan, status, billing_interval, apartments_billed,
                    addon_ttlock, addon_whitelabel, payment_method, discount_percent,
                    period_start, period_end, buyer_name, updated_at)
                   VALUES (%s, 'max', 'active', 'year', 4, 1, 0, 'invoice', 10,
                           '2026-01-15', '2027-01-15', 'Chalupa U Lesa s.r.o.', '2026-10-01T00:00:00+00:00')""",
                (active_id,),
            )
            cur.execute(
                """INSERT INTO platform_invoice
                   (owner_user_id, kind, seq_year, seq_no, number, vs, issue_date, due_date,
                    period_from, period_to, total_haler, voided, snapshot_json, created_at)
                   VALUES (%s, 'invoice', 2026, 42, '202600042', '202600042', '2026-11-01', '2026-11-15',
                           '2026-11-01', '2026-11-30', 149000, 0, '{"invoice":{"buyer_name":"Chalupa U Lesa s.r.o."}}', '2026-11-01T00:00:00+00:00')""",
                (active_id,),
            )
            cur.execute(
                """INSERT INTO platform_invoice
                   (owner_user_id, kind, seq_year, seq_no, number, vs, issue_date, due_date,
                    period_from, period_to, total_haler, paid_on, paid_via, voided, snapshot_json, created_at)
                   VALUES (%s, 'invoice', 2026, 43, '202600043', '202600043', '2026-11-05', '2026-11-19',
                           '2026-11-05', '2026-12-04', 298000, '2026-11-07', 'bank_auto', 0, '{"invoice":{"buyer_name":"Chalupa U Lesa s.r.o."}}', '2026-11-05T00:00:00+00:00')""",
                (active_id,),
            )
            cur.execute(
                """INSERT INTO bank_payment
                   (bank_tx_id, received_on, amount_haler, vs, message, status)
                   VALUES ('facelift-tx-1', '2026-11-20', 99000, '202699999', 'Unmatched transfer ref', 'unmatched')"""
            )

            # Trialing host ending soon
            cur.execute(
                """INSERT INTO user_account
                   (username, password_hash, role, active, session_version, created_at, email, display_name, email_verified_at)
                   VALUES ('petr_trial', 'x', 'host', 1, 1, '2026-11-01T00:00:00+00:00',
                           'petr@penzion.example.test', 'Petr Svoboda', '2026-11-01T01:00:00+00:00')
                   RETURNING id"""
            )
            trial_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO billing_account
                   (owner_user_id, plan, status, billing_interval, apartments_billed,
                    addon_ttlock, addon_whitelabel, payment_method, trial_ends_at, updated_at)
                   VALUES (%s, 'standard', 'trialing', 'month', 2, 0, 0, 'invoice',
                           '2026-12-02', '2026-11-01T00:00:00+00:00')""",
                (trial_id,),
            )

            # Host without a subscription (for Assign Plan card check)
            cur.execute(
                """INSERT INTO user_account
                   (username, password_hash, role, active, session_version, created_at, email, display_name)
                   VALUES ('eva_new', 'x', 'host', 1, 1, '2026-11-25T00:00:00+00:00',
                           'eva@apartman.example.test', 'Eva Dvorakova')
                   RETURNING id"""
            )
            no_sub_id = cur.fetchone()[0]

            # Seed realistic operations & alerts rows (property, stay, failing filing, feed error, failed mail, open alerts)
            cur.execute(
                """INSERT INTO apartment (owner_user_id, internal_name, active, created_at)
                   VALUES (%s, 'Chalupa U Lesa', 1, '2026-01-15T00:00:00+00:00') RETURNING id""",
                (active_id,),
            )
            apt_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO reservation (apartment_id, uid, date_from, date_to, created_at, updated_at)
                   VALUES (%s, 'ops-stay-1', '2026-11-27', '2026-12-01', '2026-11-20T00:00:00+00:00', '2026-11-20T00:00:00+00:00')
                   RETURNING id""",
                (apt_id,),
            )
            stay_id = cur.fetchone()[0]
            cur.execute(
                """INSERT INTO guest (reservation_id, surname, first_name, is_lead, submit_state, submit_attempts, created_at, updated_at)
                   VALUES (%s, 'Novak', 'Jan', 1, 'error', 2, '2026-11-27T08:00:00+00:00', '2026-11-27T09:00:00+00:00')""",
                (stay_id,),
            )
            cur.execute(
                """INSERT INTO ical_feed (apartment_id, url, label, active, last_status, last_checked_at, created_at)
                   VALUES (%s, 'https://example.test/chalupa.ics', 'Booking.com', 1, 'error', '2026-11-28T10:00:00+00:00', '2026-01-15T00:00:00+00:00')""",
                (apt_id,),
            )
            cur.execute(
                """INSERT INTO email_outbox
                   (idempotency_key, owner_user_id, kind, to_email, subject, payload, state, attempts, next_attempt_at, created_at, updated_at)
                   VALUES ('ops-mail-1', %s, 'submission_problem', 'host@example.test', 'Report issue', '{}', 'failed', 5,
                           '2026-11-28T12:00:00+00:00', '2026-11-28T11:00:00+00:00', '2026-11-28T12:00:00+00:00')""",
                (active_id,),
            )
            cur.execute(
                """INSERT INTO alert (level, kind, owner_user_id, apartment_id, reservation_id, message, created_at)
                   VALUES ('critical', 'deadline_at_risk', %s, %s, %s, 'Filing deadline within 24 hours', '2026-11-28T08:00:00+00:00')""",
                (active_id, apt_id, stay_id),
            )
            cur.execute(
                """INSERT INTO alert (level, kind, owner_user_id, apartment_id, message, created_at)
                   VALUES ('warning', 'feed_error', %s, %s, 'Calendar feed returned HTTP 503', '2026-11-28T09:30:00+00:00')""",
                (active_id, apt_id),
            )
            cur.execute(
                """INSERT INTO alert (level, kind, owner_user_id, apartment_id, reservation_id, message, created_at)
                   VALUES ('warning', 'headcount_mismatch', %s, %s, 999999, 'Two guest forms still missing', '2026-11-28T10:15:00+00:00')""",
                (active_id, apt_id),
            )
        conn.commit()
    finally:
        conn.close()
    return admin_id, active_id, no_sub_id


def _admin_cookie(go_web: dict, admin_id: int) -> str:
    payload = {"uid": admin_id, "sv": 1, "iat": int(time.time())}
    serializer = itsdangerous.URLSafeTimedSerializer(go_web["secret"], salt="ubyhost-session")
    return serializer.dumps(payload)


def check_go_admin_facelift_pages_pass_layout_lint(go_web):
    admin_id, active_id, no_sub_id = _seed_admin_and_customers(go_web["database_url"])
    cookie = _admin_cookie(go_web, admin_id)

    overflows: list[str] = []

    def check_overflow(label: str, *, open_reports: bool = False):
        def _after(page) -> None:
            assert "/admin" in page.url, f"{label}: unexpected redirect to {page.url}"
            if open_reports:
                page.evaluate("document.querySelector('#reports').open = true")
            info = page.evaluate(
                "() => ({sw: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth, w: window.innerWidth})"
            )
            if info["sw"] > info["cw"]:
                overflows.append(f"{label}@{info['w']}: scrollWidth={info['sw']} > clientWidth={info['cw']}")
        return _after

    paths = {
        "admin-home": "/admin",
        "admin-customers": "/admin/customers",
        "admin-customer": f"/admin/customers/{active_id}",
        "admin-customer-nosub": f"/admin/customers/{no_sub_id}",
        "admin-billing": "/admin/fakturace",
        "admin-billing-reports": "/admin/fakturace",
        "admin-operations": "/admin/operations",
        "admin-operations-alerts": "/admin/operations/alerts",
    }
    after = {
        k: check_overflow(k, open_reports=(k == "admin-billing-reports"))
        for k in paths
    }
    findings = lint_go_paths(
        go_web,
        paths,
        cookie,
        after=after,
    )
    assert not overflows, "Horizontal overflow detected:\n" + "\n".join(overflows)
    assert_no_layout_findings(findings)

    shots_base = os.environ.get("UBYHOST_SHOTS_DIR")
    if shots_base:
        out_dir = Path(shots_base) / "layout-lint"
        for name in (
            "admin-home",
            "admin-customers",
            "admin-customer",
            "admin-billing",
            "admin-operations",
            "admin-operations-alerts",
        ):
            for w in (390, 768, 1280):
                assert (out_dir / f"{name}-{w}.png").is_file()
