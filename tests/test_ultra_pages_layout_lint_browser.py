"""Permanent Chromium UX / layout-lint gate for ALL UbyHost Ultra routes (390/768/1280 px)."""
from __future__ import annotations

import datetime
import hashlib
import os
import time

os.environ.setdefault("UBYHOST_ULTRA_ENABLED", "1")
os.environ.setdefault("UBYHOST_PMS_ENABLED", "1")
os.environ.setdefault("UBYHOST_PMS_EMAILS", "lint_harness_host")
os.environ.setdefault("UBYHOST_ULTRA_PUBLIC", "1")
os.environ.setdefault("UBYHOST_BILLING_ENABLED", "1")

import itsdangerous
import psycopg
import pytest

pytest_plugins = ("tests.go_web_harness",)

from tests.browser_support import chromium_launch_kwargs, settle_motion
from tests.go_web_harness import (
    assert_no_layout_findings,
    lint_go_paths,
    register_static_routes,
)
import playwright.sync_api as sync_api


def _seed_ultra_world(go_web: dict) -> tuple[int, int, str]:
    """Seed realistic Ultra data across Inbox, Calendar, Pricing, Reviews, Team, Statements, and Admin PMS."""
    host_id = go_web["host_id"]
    apt_id = go_web["apartment_id"]
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        # Active Ultra-capable billing + promote host to admin so /admin/pms is also linted.
        cur.execute(
            """UPDATE user_account SET role = 'admin' WHERE id = %s""",
            (host_id,),
        )
        cur.execute(
            """INSERT INTO billing_account (
                   owner_user_id, status, plan, billing_interval, payment_method, founder, updated_at
               ) VALUES (
                   %s, 'active', 'ultra', 'month', 'card', 0, '2026-12-01T00:00:00Z'
               ) ON CONFLICT (owner_user_id) DO UPDATE SET status = 'active', plan = 'ultra', billing_interval = 'month'""",
            (host_id,),
        )
        cur.execute(
            """INSERT INTO pms_workspace (owner_user_id, provider, external_group_id, created_at, updated_at)
               VALUES (%s, 'channex', 'chx-grp-1', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')
               ON CONFLICT (owner_user_id) DO NOTHING""",
            (host_id,),
        )
        cur.execute(
            """INSERT INTO pms_space_category (
                   owner_user_id, provider, external_property_id, external_room_type_id,
                   title, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-prop-1', 'chx-rt-1',
                   'Deluxe Studios', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (host_id,),
        )
        cat_id = cur.fetchone()[0]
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
                   guide_published = true,
                   space_category_id = %s
               WHERE id = %s""",
            (cat_id, apt_id),
        )
        cur.execute(
            """INSERT INTO apartment (
                   owner_user_id, internal_name, active, permalink_token, permalink_pin,
                   stay_fee_rate_czk, space_category_id, created_at
               ) VALUES (
                   %s, 'Karlin Garden Studio', 1, 'karlin-lint-tok', '222222',
                   50, %s, '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (host_id, cat_id),
        )
        apt2_id = cur.fetchone()[0]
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
            """INSERT INTO property_rate_plan (
                   owner_user_id, apartment_id, title, currency, external_rate_plan_id,
                   base_price_minor, default_min_stay, is_default, plan_kind,
                   created_at, updated_at
               ) VALUES (
                   %s, %s, 'Flexible Standard', 'CZK', 'chx-rp-1',
                   250000, 2, true, 'flexible',
                   '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (host_id, apt_id),
        )
        rp_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO property_rate_plan (
                   owner_user_id, apartment_id, parent_rate_plan_id, plan_kind,
                   title, currency, external_rate_plan_id, base_price_minor,
                   default_min_stay, is_default, derive_offset_bps, derive_offset_minor,
                   created_at, updated_at
               ) VALUES (
                   %s, %s, %s, 'non_refundable',
                   'Non-Refundable -10%%', 'CZK', 'chx-rp-nr', 0,
                   2, false, -1000, 0,
                   '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (host_id, apt_id, rp_id),
        )
        cur.execute(
            """INSERT INTO pms_pricing_rule (
                   owner_user_id, apartment_id, title, rule_kind, channel_code,
                   days_of_week, adjustment_bps, priority, enabled, created_at, updated_at
               ) VALUES (
                   %s, %s, 'Weekend Uplift', 'weekend', 'ALL',
                   '5,6', 1500, 10, true, '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (host_id, apt_id),
        )
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, declared_guests,
                   summary, status, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-res-1', '2026-12-09', '2026-12-12', 2,
                   'Anna Lindqvist', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (apt_id,),
        )
        res_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO reservation_external_source (
                   reservation_id, owner_user_id, provider, external_booking_id,
                   ota_name, ota_reservation_code, guest_country_iso, created_at, updated_at
               ) VALUES (
                   %s, %s, 'channex', 'chx-bk-1', 'Airbnb', 'HM1234', 'SE',
                   '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (res_id, host_id),
        )
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, declared_guests,
                   summary, status, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-res-bdc', '2026-12-13', '2026-12-15', 2,
                   'Hans Weber', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               ) RETURNING id""",
            (apt_id,),
        )
        bdc_res_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO reservation_external_source (
                   reservation_id, owner_user_id, provider, external_booking_id,
                   ota_name, ota_reservation_code, guest_country_iso, created_at, updated_at
               ) VALUES (
                   %s, %s, 'channex', 'chx-bk-bdc', 'Booking.com', 'BDC555', 'DE',
                   '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (bdc_res_id, host_id),
        )
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at
               ) VALUES (
                   %s, 'channex', 'chx-res-prev', '2026-12-06', '2026-12-09',
                   'Prev Guest', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (apt_id,),
        )
        # Keep the direct reservation inside the 2026-12-09 Gantt window (same as ABB/BDC)
        # and ensure its checkout never falls on today (cleaner-card seed adds today's turnover).
        dir_to = datetime.date(2026, 12, 14)
        if datetime.date.today() == dir_to:
            dir_to = datetime.date(2026, 12, 15)
        cur.execute(
            """INSERT INTO reservation (
                   apartment_id, source, uid, date_from, date_to, summary, status, created_at, updated_at
               ) VALUES (
                   %s, 'direct', 'dir-res-2', %s, %s,
                   'Martin Dvorak', 'active', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z'
               )""",
            (apt2_id, (dir_to - datetime.timedelta(days=3)).isoformat(), dir_to.isoformat()),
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
        cur.execute(
            """INSERT INTO pms_review (
                   owner_user_id, apartment_id, provider, external_review_id, ota_name,
                   overall_score, score_scale, reviewer_name, content, reply_text,
                   is_replied, reply_state, received_at, created_at, updated_at
               ) VALUES (
                   %s, %s, 'channex', 'rev-1', 'Booking.com',
                   9.5, 10.0, 'Klara S.', 'Clean apartment and very smooth check-in.', '',
                   false, 'pending', '2026-12-08T18:00:00Z', '2026-12-08T18:00:00Z', '2026-12-08T18:00:00Z'
               )""",
            (host_id, apt_id),
        )
        cur.execute(
            """INSERT INTO workspace_member (
                   owner_user_id, email, display_name, role, property_scope_json,
                   invite_token_hash, status, invited_by_user_id, invited_at, updated_at
               ) VALUES (
                   %s, 'reception@example.test', 'Petra Reception', 'reception', '[]',
                   'hash-demo-1', 'invited', %s, '2026-12-08T12:00:00Z', '2026-12-08T12:00:00Z'
               )""",
            (host_id, host_id),
        )
        cur.execute(
            """INSERT INTO pms_unmapped_revision (
                   revision_id, provider, external_property_id, external_booking_id, status, received_at
               ) VALUES (
                   'rev-unmapped-1', 'channex', 'ext-unmapped-prop', 'bk-u1', 'new', '2026-12-09T08:00:00Z'
               ) ON CONFLICT (revision_id) DO NOTHING"""
        )
        today_iso = datetime.date.today().isoformat()
        expires_iso = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=30)).strftime("%Y-%m-%dT%H:%M:%SZ")
        clean_token = "ultra_cleaner_card_demo_token_0123456789abc"
        clean_hash = hashlib.sha256(clean_token.encode("utf-8")).hexdigest()
        cur.execute(
            """INSERT INTO cleaning_event (
                   apartment_id, scheduled_date, state, created_at, updated_at
               ) VALUES (
                   %s, %s, 'scheduled', '2026-12-09T08:00:00Z', '2026-12-09T08:00:00Z'
               )""",
            (apt2_id, today_iso),
        )
        cur.execute(
            """INSERT INTO cleaning_share (
                   owner_user_id, token_hash, expires_at, created_at
               ) VALUES (
                   %s, %s, %s, '2026-12-09T08:00:00Z'
               ) RETURNING id""",
            (host_id, clean_hash, expires_iso),
        )
        share_id = cur.fetchone()[0]
        cur.execute(
            """INSERT INTO cleaning_share_property (share_id, apartment_id) VALUES (%s, %s), (%s, %s)""",
            (share_id, apt_id, share_id, apt2_id),
        )
        recent_iso = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
        cur.execute(
            """INSERT INTO stay_event (
                   owner_user_id, apartment_id, reservation_id, stage, actor_type, grant_id, meta_json, occurred_at
               ) VALUES (
                   %s, %s, %s, 'accepted', 'system', '', '{}', %s
               )""",
            (host_id, apt_id, res_id, recent_iso),
        )
        conn.commit()
    return thread_id, apt_id, clean_token


CZECH_ENUM_LITERALS = ["arrival", "booked", "everyone", "channex", "direct", "ALL", "BDC"]
# OTA channel badges (ABB, BDC, Direct) on the gantt are deliberate brand codes, so the scan skips .pmscal-badge.
LEGACY_V1_SELECTOR = ".ui-card,.ui-stats,.ui-dl,.ui-badge-ok,.ui-badge-warn,.ui-badge-err"
SIDEBAR_OPTION_B = ["Dnes", "Ubytování", "Zprávy", "Kalendář", "Pobyty", "Poplatky z pobytu"]
SIDEBAR_RETIRED = ["Kanály", "Recenze", "Faktury", "Výkazy", "Leon"]

SIDEBAR_LABELS_JS = """() => [...document.querySelectorAll('aside.ultra-side a.nav')].map(a =>
  [...a.childNodes].filter(n => !(n.nodeType === 1 && n.matches('.badge'))).map(n => n.textContent).join('').trim())"""

ACTIVE_NAV_JS = """() => [...document.querySelectorAll('aside.ultra-side a.nav[aria-current="page"]')].map(a => a.getAttribute('href'))"""

CZECH_ENUM_JS = """(literals) => {
  const hits = [];
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const t = n.textContent.trim();
    if (!literals.includes(t)) continue;
    const el = n.parentElement;
    if (!el || el.closest('script,style,[hidden],.pmscal-badge') || getComputedStyle(el).display === 'none') continue;
    hits.push('text "' + t + '" in ' + el.tagName.toLowerCase());
  }
  for (const o of document.querySelectorAll('option')) {
    const t = o.textContent.trim();
    if (literals.includes(t)) hits.push('option "' + t + '"');
  }
  return hits;
}"""

HELP_TIPS_JS = """(vw) => {
  const out = [];
  for (const btn of document.querySelectorAll('[data-help-tip] > .help-tip-btn')) {
    if (btn.offsetParent === null) continue;
    const label = (btn.getAttribute('aria-label') || '').slice(0, 20);
    btn.click();
    const body = document.getElementById(btn.getAttribute('aria-controls') || '');
    const opened = btn.getAttribute('aria-expanded') === 'true';
    let problem = '';
    if (!opened) problem = 'did not expand';
    else if (body) {
      const r = body.getBoundingClientRect();
      if (r.left < -1 || r.right > vw + 1) problem = 'popover outside viewport (' + Math.round(r.left) + '..' + Math.round(r.right) + ')';
    }
    if (document.documentElement.scrollWidth > vw + 1) problem = problem || 'horizontal overflow while open';
    if (problem) out.push(label + ': ' + problem);
    btn.click();
  }
  return out;
}"""


def _nav_expectations(apt_id: int) -> dict[str, str | None]:
    return {
        "ultra-apartments": "/apartments",
        "ultra-apartment-detail": "/apartments",
        "ultra-channels": "/apartments",
        "ultra-inbox": "/inbox",
        "ultra-inbox-thread": "/inbox",
        "ultra-inbox-settings-leon": "/inbox",
        "ultra-inbox-settings-journey": "/inbox",
        "ultra-inbox-settings-guide": "/inbox",
        "ultra-reviews": "/inbox",
        "ultra-calendar": "/calendar",
        "ultra-calendar-gantt": "/calendar",
        "ultra-calendar-pricing-categories": "/calendar",
        "ultra-calendar-pricing-plans": "/calendar",
        "ultra-calendar-pricing-rules": "/calendar",
        "ultra-stay-fees": "/stay-fees",
        "ultra-statements": "/stay-fees",
        "ultra-invoices": "/stay-fees",
        "ultra-team": None,
    }


def _cs_paths(apt_id: int, thread_id: str) -> dict[str, str]:
    return {
        "ultra-apartments": "/apartments",
        "ultra-apartment-detail": f"/apartments/{apt_id}",
        "ultra-channels": f"/apartments/{apt_id}/channels",
        "ultra-inbox": "/inbox",
        "ultra-inbox-thread": f"/inbox/{thread_id}",
        "ultra-inbox-settings-leon": "/inbox/settings?tab=leon",
        "ultra-inbox-settings-journey": "/inbox/settings?tab=journey",
        "ultra-inbox-settings-guide": "/inbox/settings?tab=guide",
        "ultra-reviews": "/reviews",
        "ultra-calendar": "/calendar",
        "ultra-calendar-gantt": "/calendar?view=gantt",
        "ultra-calendar-pricing-categories": "/calendar/pricing?tab=categories",
        "ultra-calendar-pricing-plans": "/calendar/pricing?tab=plans",
        "ultra-calendar-pricing-rules": "/calendar/pricing?tab=rules",
        "ultra-stay-fees": "/stay-fees",
        "ultra-statements": "/statements?month=2026-12",
        "ultra-invoices": "/invoices",
        "ultra-team": "/team",
    }


@pytest.fixture(scope="module")
def ultra_world(go_web):
    return _seed_ultra_world(go_web)


def test_all_ultra_pages_pass_layout_lint(go_web, go_cookie, ultra_world):
    thread_id, apt_id, clean_token = ultra_world
    paths = {
        "ultra-today": "/",
        "ultra-inbox": "/inbox",
        "ultra-inbox-thread": f"/inbox/{thread_id}",
        "ultra-inbox-settings": "/inbox/settings",
        "ultra-calendar": "/calendar?start=2026-12-09",
        "ultra-calendar-gantt": "/calendar?view=gantt&start=2026-12-09",
        "ultra-calendar-pricing": "/calendar/pricing",
        "ultra-channels-hub": "/channels",
        "ultra-channels": f"/apartments/{apt_id}/channels",
        "ultra-cleaner-card": f"/cleaning/shared/{clean_token}",
        "ultra-billing": "/predplatne",
        "ultra-reviews": "/reviews",
        "ultra-team": "/team",
        "ultra-statements": "/statements?month=2026-12",
        "ultra-admin-pms": "/admin/pms",
        "ultra-public": "/ultra",
    }
    findings = lint_go_paths(go_web, paths, go_cookie)
    assert_no_layout_findings(findings)


def test_ultra_czech_pages_pass_layout_lint_and_interactions(go_web, go_cookie, ultra_world):
    thread_id, apt_id, _ = ultra_world
    paths = _cs_paths(apt_id, thread_id)
    nav_expect = _nav_expectations(apt_id)
    problems: list[str] = []

    def check(name: str):
        def run(page):
            width = page.viewport_size["width"]
            where = f"{name}@{width}"
            got_nav = page.evaluate(ACTIVE_NAV_JS)
            want = nav_expect.get(name)
            if want is None and name in nav_expect:
                if got_nav:
                    problems.append(f"{where}: sidebar highlights {got_nav}, want none")
            elif want is not None and got_nav != [want]:
                problems.append(f"{where}: sidebar aria-current {got_nav}, want [{want}]")
            legacy = page.evaluate(
                "(sel) => document.body.classList.contains('v2') ? document.querySelectorAll(sel).length : 0",
                LEGACY_V1_SELECTOR,
            )
            if legacy:
                problems.append(f"{where}: {legacy} legacy v1 class element(s) on a v2 page")
            for hit in page.evaluate(CZECH_ENUM_JS, CZECH_ENUM_LITERALS):
                problems.append(f"{where}: raw English enum {hit}")
            for hit in page.evaluate(HELP_TIPS_JS, width):
                problems.append(f"{where}: help tip {hit}")
        return run

    after = {name: check(name) for name in paths}
    findings = lint_go_paths(go_web, paths, go_cookie, after=after, lang="cs")
    assert_no_layout_findings(findings)
    assert not problems, f"{len(problems)} Czech/interaction problems:\n" + "\n".join(problems[:60])


def test_ultra_calendar_day_opens_ari_panel(go_web, go_cookie):
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        for width in (390, 1280):
            ctx = browser.new_context(viewport={"width": width, "height": 1000})
            ctx.add_cookies(
                [
                    {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                    {"name": "ubyhost_lang", "value": "cs", "url": base + "/"},
                ]
            )
            register_static_routes(ctx)
            page = ctx.new_page()
            page.goto(f"{base}/calendar?view=month&start=2026-12-09")
            page.wait_for_load_state("networkidle")
            day = page.locator("a.cal-day-number").first
            day.click()
            page.wait_for_load_state("networkidle")
            panel = page.locator("#pmscal-ari")
            panel.wait_for(state="visible")
            settle_motion(page)
            box = panel.bounding_box()
            assert box is not None and box["x"] >= -1 and box["x"] + box["width"] <= width + 1, (
                f"ARI panel outside {width}px viewport: {box}"
            )
            overflow = page.evaluate("() => document.documentElement.scrollWidth - window.innerWidth")
            assert overflow <= 0, f"horizontal overflow {overflow}px at {width}px with ARI open"
            preset = page.locator('#pmscal-ari [data-pmscal-preset="30"]')
            assert preset.count() == 1, "30-day preset missing from the ARI panel"
            preset.click()
            assert page.evaluate("() => document.documentElement.scrollWidth - window.innerWidth") <= 0
            ctx.close()
        browser.close()


def test_ultra_desktop_and_mobile_menus_and_ota_badges(go_web, go_cookie):
    """Click through the Zprávy/Poplatky tabs to /reviews and /statements and the account menu or More sheet to /team, and verify BDC/ABB/Direct gantt badges."""
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())

        # 1. Desktop (1280px): calendar Gantt shows ABB, BDC, Direct badges; account menu reaches /reviews, /statements, /team.
        ctx_desk = browser.new_context(viewport={"width": 1280, "height": 1000})
        ctx_desk.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
            ]
        )
        register_static_routes(ctx_desk)
        page = ctx_desk.new_page()
        page.goto(f"{base}/calendar?view=gantt&start=2026-12-09")
        page.wait_for_load_state("networkidle")
        badges = [el.inner_text().strip() for el in page.locator(".pmscal-badge").all()]
        assert "ABB" in badges and "BDC" in badges and "Direct" in badges, f"expected ABB, BDC, Direct badges, got {badges}"

        with page.expect_navigation(url="**/inbox*"):
            page.locator('.ultra-side a.nav[href="/inbox"]').click()
        with page.expect_navigation(url="**/reviews*"):
            page.locator('[data-sub-tabs] a.ui-tab[href="/reviews"]').click()
        active = page.locator('.ultra-side a.nav[aria-current="page"]').get_attribute("href")
        assert active == "/inbox", f"reviews must highlight Zprávy, got {active}"
        with page.expect_navigation(url="**/stay-fees*"):
            page.locator('.ultra-side a.nav[href="/stay-fees"]').click()
        with page.expect_navigation(url="**/statements*"):
            page.locator('[data-sub-tabs] a.ui-tab[href="/statements"]').click()
        active = page.locator('.ultra-side a.nav[aria-current="page"]').get_attribute("href")
        assert active == "/stay-fees", f"statements must highlight Poplatky z pobytu, got {active}"
        page.locator("details[data-host-account] > summary").click()
        page.locator("[data-ultra-nav-team]").wait_for(state="visible")
        with page.expect_navigation(url="**/team*"):
            page.locator("[data-ultra-nav-team]").click()
        assert "/team" in page.url, f"desktop account menu landed on {page.url}, want /team"
        ctx_desk.close()

        # 2. Mobile (390px): tap bottom tabbar More -> /team; sub-tabs reach /reviews and /statements.
        ctx_mob = browser.new_context(viewport={"width": 390, "height": 900})
        ctx_mob.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
            ]
        )
        register_static_routes(ctx_mob)
        mpage = ctx_mob.new_page()
        mpage.goto(f"{base}/inbox")
        mpage.wait_for_load_state("networkidle")
        with mpage.expect_navigation(url="**/reviews*"):
            mpage.locator('[data-sub-tabs] a.ui-tab[href="/reviews"]').click()
        mpage.goto(f"{base}/stay-fees")
        mpage.wait_for_load_state("networkidle")
        with mpage.expect_navigation(url="**/statements*"):
            mpage.locator('[data-sub-tabs] a.ui-tab[href="/statements"]').click()
        mpage.goto(f"{base}/calendar?start=2026-12-09")
        mpage.wait_for_load_state("networkidle")
        mpage.locator('nav.ultra-tabbar a[data-sheet-open="more-sheet"]').click()
        mpage.locator("[data-ultra-more-team]").wait_for(state="visible")
        with mpage.expect_navigation(url="**/team*"):
            mpage.locator("[data-ultra-more-team]").click()
        assert "/team" in mpage.url, f"mobile more sheet landed on {mpage.url}, want /team"
        ctx_mob.close()
        browser.close()


def test_ultra_calendar_views_segments_and_year_scale(go_web, go_cookie, ultra_world):
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        for width in (390, 1280):
            ctx = browser.new_context(viewport={"width": width, "height": 1000})
            ctx.add_cookies(
                [
                    {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                    {"name": "ubyhost_lang", "value": "cs", "url": base + "/"},
                ]
            )
            register_static_routes(ctx)
            page = ctx.new_page()
            page.goto(f"{base}/calendar?view=month&month=2026-12")
            page.wait_for_load_state("networkidle")
            assert page.locator(".cal-segment").count() >= 2, "Kalendář and Měsíc/Týden/Rok segmented controls must render"
            assert page.locator(".pmscal-pill").count() == 0, "retired pill switcher still rendered"
            page.locator('.cal-scale-segment button[value="year"]').click()
            page.wait_for_load_state("networkidle")
            assert page.locator(".cal-year-grid .cal-mini").count() == 12, "year view must show twelve mini months"
            overflow = page.evaluate("() => document.documentElement.scrollWidth - window.innerWidth")
            assert overflow <= 0, f"horizontal overflow {overflow}px on the year view at {width}px"
            page.locator('.cal-scale-segment button[value="week"]').click()
            page.wait_for_load_state("networkidle")
            assert page.locator(".cal-week").count() == 1, "week view must show one row of seven days"
            ctx.close()
        ctx = browser.new_context(viewport={"width": 1280, "height": 1000})
        ctx.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "cs", "url": base + "/"},
            ]
        )
        register_static_routes(ctx)
        page = ctx.new_page()
        page.goto(f"{base}/calendar?view=gantt&days=365&start=2026-01-01")
        page.wait_for_load_state("networkidle")
        assert page.locator('.cal-window-segment button[value="365"]').get_attribute("aria-pressed") == "true"
        assert page.locator(".pmscal-desktop .pmscal-row-head .pmscal-cell-date").count() == 365
        ctx.close()
        browser.close()


def test_ultra_sidebar_option_b_and_calendar_month_default(go_web, go_cookie):
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        ctx = browser.new_context(viewport={"width": 1280, "height": 1000})
        ctx.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "cs", "url": base + "/"},
            ]
        )
        register_static_routes(ctx)
        page = ctx.new_page()
        page.goto(f"{base}/calendar?start=2026-12-09")
        page.wait_for_load_state("networkidle")

        labels = page.evaluate(SIDEBAR_LABELS_JS)
        assert labels == SIDEBAR_OPTION_B, f"sidebar must be Option B 2+2+2, got {labels}"
        sidebar_text = page.locator("aside.ultra-side").inner_text()
        for retired in SIDEBAR_RETIRED:
            assert retired not in sidebar_text, f"{retired!r} must not sit in the top-level sidebar"
        assert page.locator("aside.ultra-side nav.side-nav").count() == 3

        assert page.locator("[data-pmscal-grid]").first.is_visible(), "/calendar must default to the Month view"
        assert page.locator("[data-pmscal-grid]").count() == 1

        page.goto(f"{base}/calendar?view=gantt&start=2026-12-09")
        page.wait_for_load_state("networkidle")
        badges = {el.inner_text().strip() for el in page.locator(".pmscal-badge").all()}
        assert {"ABB", "BDC", "Direct"} <= badges, f"gantt must show ABB, BDC, Direct badges, got {badges}"
        ctx.close()
        browser.close()
