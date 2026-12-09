"""Browser UX gate for UbyHost Ultra Inbox & Settings (Phase M1, 390/768/1280 px)."""
from __future__ import annotations

import os

os.environ.setdefault("UBYHOST_PMS_ENABLED", "1")
os.environ.setdefault("UBYHOST_PMS_EMAILS", "lint_harness_host")

import psycopg
import pytest

pytest_plugins = ("tests.go_web_harness",)

from tests.go_web_harness import (
    assert_no_layout_findings,
    lint_go_paths,
)


def _seed_ultra_inbox(go_web: dict) -> int:
    """Seed realistic Ultra PMS data: stay, guests, TTLock, turnaround, threads, draft, and workspace Guide card."""
    host_id = go_web["host_id"]
    apt_id = go_web["apartment_id"]
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        cur.execute(
            """INSERT INTO billing_account (
                   owner_user_id, status, plan, payment_method, founder, updated_at
               ) VALUES (
                   %s, 'active', 'max', 'card', 0, '2026-12-01T00:00:00Z'
               ) ON CONFLICT (owner_user_id) DO UPDATE SET status = 'active'""",
            (host_id,),
        )
        cur.execute(
            """UPDATE apartment
               SET permalink_token = 'ultra-lint-tok',
                   uby_idub = 'IDUB99',
                   uby_ws_user = 'u',
                   uby_ws_password_enc = 'p',
                   stay_fee_rate_czk = 50,
                   stay_fee_collect = 0,
                   lock_provider = 'ttlock',
                   lock_id = 'lock-42',
                   guide_published = true
               WHERE id = %s""",
            (apt_id,),
        )
        cur.execute(
            """INSERT INTO pms_property_map (
                   apartment_id, owner_user_id, provider, external_property_id,
                   external_room_type_id, external_rate_plan_id,
                   chat_enabled, auto_welcome_enabled, auto_reminder_enabled,
                   status, created_at, updated_at
               ) VALUES (
                   %s, %s, 'channex', 'chx-prop-1', 'chx-rt-1', 'chx-rp-1',
                   true, true, true, 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) ON CONFLICT (apartment_id) DO NOTHING""",
            (apt_id, host_id),
        )
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, declared_guests,
                   status, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-res-1', '2026-12-09', '2026-12-12', 2,
                   'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (apt_id,),
        )
        res_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, status, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-res-prev', '2026-12-06', '2026-12-09',
                   'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (apt_id,),
        )
        cur.execute(
            """INSERT INTO guest (
                   reservation_id, is_lead, nationality, entered_by,
                   filled_at, identity_verified_at, submit_state, submit_attempts,
                   created_at, updated_at
               ) VALUES (
                   %s, 1, 'DEU', 'guest',
                   '2026-12-08T10:00:00Z', '2026-12-08T11:00:00Z', 'sent', 1,
                   '2026-12-08T10:00:00Z', '2026-12-08T11:00:00Z'
               )""",
            (res_id,),
        )
        cur.execute(
            """INSERT INTO door_code (
                   reservation_id, apartment_id, lock_id, pin_enc, state,
                   valid_from, valid_to, created_at, updated_at
               ) VALUES (
                   %s, %s, 'lock-42', 'enc-pin', 'active',
                   '2026-12-09T15:00:00Z', '2026-12-12T11:00:00Z',
                   '2026-12-08T12:00:00Z', '2026-12-08T12:00:00Z'
               )""",
            (res_id, apt_id),
        )
        cur.execute(
            """INSERT INTO inbox_thread (
                   owner_user_id, apartment_id, reservation_id, provider,
                   external_thread_id, channel_name, guest_display_name,
                   is_inquiry, is_closed, needs_host,
                   last_message_at, created_at, updated_at
               ) VALUES (
                   %s, %s, %s, 'channex',
                   'ext-thr-1', 'Airbnb', 'Anna Lindqvist',
                   false, false, true,
                   '2026-12-09T09:30:00Z', '2026-12-09T09:00:00Z', '2026-12-09T09:30:00Z'
               ) RETURNING id""",
            (host_id, apt_id, res_id),
        )
        thread_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO inbox_thread (
                   owner_user_id, apartment_id, reservation_id, provider,
                   external_thread_id, channel_name, guest_display_name,
                   is_inquiry, is_closed, needs_host,
                   last_message_at, created_at, updated_at
               ) VALUES (
                   %s, %s, NULL, 'channex',
                   'ext-thr-2', 'Airbnb', 'Lukas Novak',
                   true, false, true,
                   '2026-12-09T08:15:00Z', '2026-12-09T08:15:00Z', '2026-12-09T08:15:00Z'
               )""",
            (host_id, apt_id),
        )
        cur.execute(
            """INSERT INTO inbox_message (
                   thread_id, owner_user_id, external_message_id, sender, body, state,
                   leon_kind, leon_sources_json, leon_upset, leon_host_summary,
                   last_error, created_at, sent_at
               ) VALUES
               (%s, %s, 'ext-m-1', 'guest', 'Hi! What is the Wi-Fi network name and is early check-in possible?', 'sent', '', '[]', false, '', '', '2026-12-09T09:20:00Z', '2026-12-09T09:20:00Z'),
               (%s, %s, '', 'leon', 'Hello Anna, the Wi-Fi network is UbyGuest. Standard check-in starts at 15:00 because another guest departs today.', 'draft', 'answer', '["c12"]', false, '', '', '2026-12-09T09:21:00Z', NULL)""",
            (thread_id, host_id, thread_id, host_id),
        )
        cur.execute(
            """INSERT INTO guide_item (
                   apartment_id, owner_user_id, topic, kind, title, location, steps, watch_out,
                   video_url, visibility, state, source, sort_order, created_at, updated_at
               ) VALUES (
                   NULL, %s, 'wifi', 'custom', 'Workspace Wi-Fi info', 'Living room router',
                   'Connect to UbyGuest network.', '', '', 'booked', 'done', 'host', 900,
                   '2026-12-09T09:00:00Z', '2026-12-09T09:00:00Z'
               )""",
            (host_id,),
        )
        conn.commit()
    return thread_id


def test_ultra_inbox_and_settings_pass_layout_lint(go_web, go_cookie):
    thread_id = _seed_ultra_inbox(go_web)
    paths = {
        "ultra-inbox": "/inbox",
        "ultra-inbox-thread": f"/inbox/{thread_id}",
        "ultra-inbox-settings": "/inbox/settings",
    }
    findings = lint_go_paths(go_web, paths, go_cookie)
    assert_no_layout_findings(findings)
