"""Go admin facelift (PR A) layout-lint & UX gate browser tests.

Boots the real Go ubyhost-web binary against throwaway PostgreSQL, seeds an
admin and realistic customers (active, trialing, overdue), verifies zero
layout-lint findings and zero horizontal overflow at 390/768/1280 px on
/admin, /admin/customers, and /admin/customers/{id}, and saves screenshots.
"""
from __future__ import annotations

import os
import time
from pathlib import Path

import itsdangerous
import psycopg
import pytest

from tests.go_web_harness import (  # noqa: F401
    assert_no_layout_findings,
    go_web,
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

            # Active host with full subscription, invoice, activity, and operator log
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
                    period_start, period_end, updated_at)
                   VALUES (%s, 'max', 'active', 'year', 4, 1, 0, 'invoice', 10,
                           '2026-01-15', '2027-01-15', '2026-10-01T00:00:00+00:00')""",
                (active_id,),
            )
            cur.execute(
                """INSERT INTO platform_invoice
                   (owner_user_id, kind, seq_year, seq_no, number, vs, issue_date, due_date,
                    period_from, period_to, total_haler, voided, snapshot_json, created_at)
                   VALUES (%s, 'invoice', 2026, 42, '202600042', '202600042', '2026-10-01', '2026-10-15',
                           '2026-10-01', '2026-10-31', 149000, 0, '{}', '2026-10-01T00:00:00+00:00')""",
                (active_id,),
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
        conn.commit()
    finally:
        conn.close()
    return admin_id, active_id, no_sub_id


def _admin_cookie(go_web: dict, admin_id: int) -> str:
    payload = {"uid": admin_id, "sv": 1, "iat": int(time.time())}
    serializer = itsdangerous.URLSafeTimedSerializer(go_web["secret"], salt="ubyhost-session")
    return serializer.dumps(payload)


def test_go_admin_facelift_pages_pass_layout_lint(go_web):
    admin_id, active_id, no_sub_id = _seed_admin_and_customers(go_web["database_url"])
    cookie = _admin_cookie(go_web, admin_id)

    overflows: list[str] = []

    def check_overflow(label: str):
        def _after(page) -> None:
            assert "/admin" in page.url, f"{label}: unexpected redirect to {page.url}"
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
    }
    findings = lint_go_paths(
        go_web,
        paths,
        cookie,
        after={k: check_overflow(k) for k in paths},
    )
    assert not overflows, "Horizontal overflow detected:\n" + "\n".join(overflows)
    assert_no_layout_findings(findings)

    shots_base = os.environ.get("UBYHOST_SHOTS_DIR")
    if shots_base:
        out_dir = Path(shots_base) / "layout-lint"
        for name in ("admin-home", "admin-customers", "admin-customer"):
            for w in (390, 768, 1280):
                assert (out_dir / f"{name}-{w}.png").is_file()
