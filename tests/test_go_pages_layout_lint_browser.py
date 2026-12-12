"""Layout lint for Go-served host pages (brief 1668)."""
from __future__ import annotations

import os
from pathlib import Path

os.environ.setdefault("UBYHOST_APIFY_TOKEN", "harness-apify-token")

import psycopg
import pytest

pytest_plugins = ("tests.go_web_harness",)

REQUIRE_BROWSER = os.environ.get("UBYHOST_REQUIRE_BROWSER") == "1"
if REQUIRE_BROWSER:
    import playwright.sync_api as sync_api
else:
    sync_api = pytest.importorskip("playwright.sync_api")

from tests.browser_support import chromium_launch_kwargs
from tests.go_web_harness import (
    LINT,
    SHOT_WIDTHS,
    assert_no_layout_findings,
    lint_go_paths,
    register_static_routes,
    settle_motion,
)

GO_PATHS = {
    "guide": "/apartments/{apt}/guide",
    "leon": "/apartments/{apt}/leon",
    "guide-qr": "/apartments/{apt}/guide/qr",
    "guide-quick": "/apartments/{apt}/guide/quick",
    "guide-card-wifi": "/apartments/{apt}/guide/{item}",
}


def _resolved_paths(go_web: dict, item_id: int | None = None) -> dict[str, str]:
    apt = go_web["apartment_id"]
    paths: dict[str, str] = {}
    for name, template in GO_PATHS.items():
        if name == "guide-card-wifi":
            if item_id is None:
                continue
            paths[name] = template.format(apt=apt, item=item_id)
        else:
            paths[name] = template.format(apt=apt)
    return paths


def _wifi_item_id(go_web: dict, cookie: str) -> int:
    base = go_web["base_url"]
    apt = go_web["apartment_id"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        context = browser.new_context()
        register_static_routes(context)
        context.add_cookies(
            [
                {"name": "ubyhost_session", "value": cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
            ]
        )
        page = context.new_page()
        page.goto(f"{base}/apartments/{apt}/guide")
        page.wait_for_load_state("networkidle")
        browser.close()
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        cur.execute(
            "SELECT id FROM guide_item WHERE apartment_id = %s AND kind = 'wifi'",
            (apt,),
        )
        row = cur.fetchone()
        assert row, "wifi guide_item missing after first /guide visit"
        return row[0]


def test_go_host_pages_pass_the_layout_lint(go_web, go_cookie):
    item_id = _wifi_item_id(go_web, go_cookie)
    paths = _resolved_paths(go_web, item_id)
    order = ("guide", "leon", "guide-qr", "guide-quick", "guide-card-wifi")
    findings = lint_go_paths(go_web, {k: paths[k] for k in order}, go_cookie)
    assert_no_layout_findings(findings)


def test_go_harness_signs_in_and_loads_css(go_web, go_cookie):
    apt = go_web["apartment_id"]
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        context = browser.new_context(viewport={"width": 390, "height": 900})
        register_static_routes(context)
        context.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
            ]
        )
        page = context.new_page()
        response = page.goto(f"{base}/apartments/{apt}/guide")
        assert response and response.status == 200
        assert "Layout lint flat" in page.inner_text("body")
        serif = page.evaluate(
            "() => window.getComputedStyle(document.body).fontFamily.toLowerCase()"
        )
        assert "times" not in serif and serif != "serif"
        browser.close()


def _hide_security_prompt(go_web: dict) -> None:
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        cur.execute(
            "UPDATE user_account SET two_factor_prompted_at = '2026-01-01T00:00:00+00:00' WHERE id = %s",
            (go_web["host_id"],),
        )
        conn.commit()


def _seed_url_notice(go_web: dict, count: int) -> None:
    apt = go_web["apartment_id"]
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        cur.execute("DELETE FROM guide_import WHERE apartment_id = %s", (apt,))
        cur.execute(
            """INSERT INTO guide_import (apartment_id, source, url, status, codes_left_out, used_at, created_at)
               VALUES (%s, 'url', 'https://www.notion.so/test/page', 'used', %s, '2026-01-02', '2026-01-01')""",
            (apt, count),
        )
        conn.commit()


def test_go_guide_import_public_url_states_pass_the_lint(go_web, go_cookie):
    _hide_security_prompt(go_web)
    apt = go_web["apartment_id"]
    path = f"/apartments/{apt}/guide"
    cases = [
        ("empty", path, None),
        ("notice", path, 3),
        ("notice-one", path, 1),
        ("error", path + "?err=flash.error.guide_import_public_url#import", None),
        ("queued", path + "?msg=flash.guest_guide.import_queued#import", None),
    ]
    findings: list = []
    for label, url, notice in cases:
        if notice is not None:
            _seed_url_notice(go_web, notice)
        elif label == "empty":
            with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
                cur.execute("DELETE FROM guide_import WHERE apartment_id = %s", (apt,))
                conn.commit()
        findings.extend(
            lint_go_paths(
                go_web,
                {label: url},
                go_cookie,
                shot_labels={label: f"guide-import-url-{label}"},
            )
        )
    assert_no_layout_findings(findings)


def test_go_guide_external_link_states_pass_the_lint(go_web, go_cookie):
    apt = go_web["apartment_id"]
    base = go_web["base_url"]
    guide = f"/apartments/{apt}/guide"
    guide_hash = guide + "#external"
    findings: list[dict] = []
    out = Path(os.environ.get("UBYHOST_SHOTS_DIR", "/tmp/shots1664")) / "layout-lint"
    out.mkdir(parents=True, exist_ok=True)

    def run_lint(page, label: str) -> None:
        page.wait_for_load_state("networkidle")
        settle_motion(page)
        page.evaluate("window.scrollTo(0, 0)")
        for item in page.evaluate(LINT):
            findings.append({"route": label, "width": page.viewport_size["width"], "finding": item})
        width = page.viewport_size["width"]
        page.screenshot(path=str(out / f"guide-external-{label}-{width}.png"), full_page=True)

    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        for width in SHOT_WIDTHS:
            context = browser.new_context(viewport={"width": width, "height": 1200})
            register_static_routes(context)
            context.add_cookies(
                [
                    {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                    {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
                ]
            )
            page = context.new_page()
            with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
                cur.execute(
                    "UPDATE apartment SET guide_external_url = NULL WHERE id = %s", (apt,)
                )
                conn.commit()
            response = page.goto(f"{base}{guide_hash}")
            assert response and response.status < 400
            run_lint(page, "empty")

            page.goto(f"{base}{guide}")
            page.locator("#external").evaluate("el => { el.open = true; }")
            page.fill('input[name="guide_external_url"]', "https://www.notion.so/page")
            page.locator("#external form button.ui-btn-secondary").click()
            page.wait_for_load_state("networkidle")
            response = page.goto(f"{base}{guide_hash}")
            assert response and response.status < 400
            run_lint(page, "saved")

            page.goto(f"{base}{guide_hash}")
            page.locator("#external").evaluate("el => { el.open = true; }")
            page.fill('input[name="guide_external_url"]', "https://h.cz:8443")
            page.locator("#external form button.ui-btn-secondary").click()
            page.wait_for_load_state("networkidle")
            run_lint(page, "error")
            context.close()
        browser.close()
    assert_no_layout_findings(findings)


def test_go_harness_rejects_a_signed_out_request(go_web):
    apt = go_web["apartment_id"]
    base = go_web["base_url"]
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        context = browser.new_context()
        page = context.new_page()
        response = page.goto(f"{base}/apartments/{apt}/guide", wait_until="commit")
        final_url = page.url
        status = response.status if response else 0
        browser.close()
    if "/login" in final_url:
        assert status in (200, 302, 303, 307, 308)
        return
    assert status in (401, 403), f"expected auth failure, got {status} url={final_url}"


def _access_enc(plain: str) -> str:
    from tests.go_web_harness import encrypt_secret

    return encrypt_secret(plain)


def _access_clear(cur, apt: int) -> None:
    cur.execute("DELETE FROM apartment_entry_code WHERE apartment_id = %s", (apt,))
    cur.execute("UPDATE apartment SET lock_id = NULL, guide_external_url = NULL WHERE id = %s", (apt,))


def _access_seed(cur, apt: int, rows: list[tuple]) -> None:
    for pos, code_type, label, plain, until in rows:
        cur.execute(
            """INSERT INTO apartment_entry_code
               (apartment_id, position, code_type, custom_label, code_enc, valid_until, created_at, updated_at)
               VALUES (%s, %s, %s, %s, %s, %s, '2026-01-01T00:00:00+00:00', '2026-01-01T00:00:00+00:00')""",
            (apt, pos, code_type, label, _access_enc(plain), until),
        )


def test_phase1_property_door_and_guide_layout_lint(go_web, go_cookie):
    apt = go_web["apartment_id"]
    paths: dict[str, str] = {
        "prop-lock-no-codes": f"/apartments/{apt}?view=settings&section=lock",
        "prop-guide": f"/apartments/{apt}/guide",
    }
    setups = {
        "prop-lock-codes": ([(1, "gate", None, "1234", None)], False),
        "prop-lock-ttlock-codes": ([(1, "gate", None, "1234", None)], True),
    }
    all_findings: list = []
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        _access_clear(cur, apt)
        cur.execute("UPDATE apartment SET lock_id = NULL WHERE id = %s", (apt,))
        conn.commit()
        all_findings.extend(
            lint_go_paths(go_web, {"prop-lock-no-codes": paths["prop-lock-no-codes"]}, go_cookie)
        )
        for name, (rows, with_lock) in setups.items():
            _access_clear(cur, apt)
            if with_lock:
                cur.execute("UPDATE apartment SET lock_provider = 'ttlock', lock_id = 'lint-lock' WHERE id = %s", (apt,))
            else:
                cur.execute("UPDATE apartment SET lock_id = NULL WHERE id = %s", (apt,))
            _access_seed(cur, apt, rows)
            conn.commit()
            all_findings.extend(
                lint_go_paths(
                    go_web,
                    {name: f"/apartments/{apt}?view=settings&section=lock"},
                    go_cookie,
                    shot_labels={name: name},
                )
            )
        all_findings.extend(lint_go_paths(go_web, {"prop-guide": paths["prop-guide"]}, go_cookie))
    assert_no_layout_findings(all_findings)


def test_go_access_page_states_pass_the_layout_lint(go_web, go_cookie):
    apt = go_web["apartment_id"]
    base_path = f"/apartments/{apt}/access"
    long_label = "A" * 30 + " " + "B" * 29
    setups: dict[str, tuple[str, list[tuple]]] = {
        "access-empty": ("", []),
        "access-one": ("", [(1, "gate", None, "1234", None)]),
        "access-three": (
            "",
            [
                (1, "gate", None, "1001", None),
                (2, "building_entrance", None, "2002", None),
                (3, "garage", None, "3003", None),
            ],
        ),
        "access-other": ("?edit=1", [(1, "other", long_label, "9999", None)]),
        "access-expired": ("", [(1, "gate", None, "1234", "2020-01-01")]),
        "access-error": ("?add=1", []),
        "access-replaced": ("?edit=1", [(1, "gate", None, "1234", None)]),
        "access-preview-lock": ("", [(1, "gate", None, "4321", None)]),
        "access-preview-nolock": ("", [(1, "bike_room", None, "5555", None)]),
    }
    def _access_replace(page) -> None:
        page.locator('form#access-form input[name="code"]').fill("5678")
        page.locator('form#access-form button[type="submit"]').click()

    after = {"access-replaced": _access_replace}
    all_findings: list[dict] = []
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        for name, (suffix, rows) in setups.items():
            _access_clear(cur, apt)
            if name == "access-preview-lock":
                cur.execute("UPDATE apartment SET lock_id = 'lint-lock' WHERE id = %s", (apt,))
            if name == "access-other":
                cur.execute(
                    "UPDATE apartment SET guide_external_url = %s WHERE id = %s",
                    ("https://www.notion.so/page", apt),
                )
            if rows:
                _access_seed(cur, apt, rows)
            conn.commit()
            paths = {name: base_path + suffix}
            all_findings.extend(
                lint_go_paths(go_web, paths, go_cookie, shot_labels={name: name}, after=after)
            )
    assert_no_layout_findings(all_findings)

    base = go_web["base_url"]
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        _access_clear(cur, apt)
        conn.commit()
    with sync_api.sync_playwright() as playwright:
        browser = playwright.chromium.launch(**chromium_launch_kwargs())
        context = browser.new_context(java_script_enabled=False, viewport={"width": 390, "height": 900})
        register_static_routes(context)
        context.add_cookies(
            [
                {"name": "ubyhost_session", "value": go_cookie, "url": base + "/"},
                {"name": "ubyhost_lang", "value": "en", "url": base + "/"},
            ]
        )
        page = context.new_page()
        page.goto(f"{base}{base_path}?add=1")
        page.wait_for_selector("form#access-form, form[action$='/access']")
        page.select_option("select[name=code_type]", "other")
        page.fill('input[name="code"]', "n1")
        page.locator("form#access-form button[type=submit], form[action$='/access'] button[type=submit]").first.click()
        page.wait_for_load_state("networkidle")
        assert "Add a name for Other" in page.inner_text("body") or "other_label" in page.url
        assert page.locator('input[name="custom_label"]').count() == 1
        browser.close()




LEON_TERMS_VERSION = "2026-10-25"


def _leon_seed_live_guide(cur, apt: int) -> None:
    """guide_published plus at least one Done card so Leon sees a live guide."""
    cur.execute(
        "UPDATE apartment SET guide_published = TRUE, leon_enabled = 0, leon_terms_version = NULL WHERE id = %s",
        (apt,),
    )
    cur.execute("SELECT id FROM guide_item WHERE apartment_id = %s AND state = 'done' LIMIT 1", (apt,))
    if cur.fetchone() is not None:
        return
    cur.execute("SELECT COUNT(*) FROM guide_item WHERE apartment_id = %s", (apt,))
    if cur.fetchone()[0] == 0:
        cur.execute(
            """INSERT INTO guide_item (apartment_id, topic, kind, state, sort_order, created_at, updated_at)
               VALUES (%s, 'arrival', 'wifi', 'done', 0, '2026-01-01T00:00:00+00:00', '2026-01-01T00:00:00+00:00')""",
            (apt,),
        )
        return
    cur.execute(
        """UPDATE guide_item SET state = 'done'
           WHERE apartment_id = %s AND id = (
             SELECT id FROM guide_item WHERE apartment_id = %s ORDER BY sort_order, id LIMIT 1
           )""",
        (apt, apt),
    )


def _assert_leon_on(page) -> None:
    assert "Leon is on" in page.locator("#leon-status-h").inner_text()
    assert page.locator('[data-leon-page] a.ui-link[href*="leon/setup/try"]').count() > 0


def _assert_leon_kv_separated(page) -> None:
    """At 390px, visible Activity labels and values must not glue on one baseline."""
    if page.viewport_size is None or page.viewport_size.get("width") != 390:
        return
    rows = page.locator("[data-leon-page] .leon-status-card .ui-kv-row")
    for i in range(rows.count()):
        row = rows.nth(i)
        label = row.locator(".ui-kv-label").first
        value = row.locator(".ui-kv-value").first
        if label.count() == 0 or value.count() == 0:
            continue
        lb = label.bounding_box()
        vb = value.bounding_box()
        assert lb and vb, f"leon kv row {i}: missing box"
        stacked = vb["y"] >= lb["y"] + lb["height"] - 0.5
        separated = vb["x"] >= lb["x"] + lb["width"] + 8
        assert stacked or separated, (
            f"leon kv row {i}: label/value glued label={lb} value={vb}"
        )


def _assert_leon_on_terms_details(page) -> None:
    from tests.browser_support import settle_motion

    details = page.locator("details.leon-details")
    if details.count() == 0:
        return
    details.evaluate("el => el.setAttribute('open', 'open')")
    settle_motion(page)
    page.wait_for_timeout(50)
    card = details.bounding_box()
    assert card, "leon-on: leon-details card missing bounding box"
    kv = details.locator(".ui-kv-row")
    assert kv.count() >= 1, "leon-on: expected accepted-terms rows in details"
    assert kv.filter(has_text="2026-10-25").count() >= 1
    privacy = details.locator("p.ui-sub").last
    priv_box = privacy.bounding_box()
    assert priv_box, "leon-on: privacy paragraph not visible in details"
    assert priv_box["x"] + priv_box["width"] <= card["x"] + card["width"] + 1
    assert priv_box["y"] + priv_box["height"] <= card["y"] + card["height"] + 1
    for i in range(kv.count()):
        row = kv.nth(i)
        rb = row.bounding_box()
        assert rb and rb["width"] > 0 and rb["height"] > 0, f"leon-on: kv row {i} clipped"
        assert rb["x"] + rb["width"] <= card["x"] + card["width"] + 1
        assert rb["y"] + rb["height"] <= card["y"] + card["height"] + 1
        inset = rb["x"] - card["x"]
        assert inset >= 12, f"leon-on: kv row {i} flush to card edge (inset {inset})"


def _assert_leon_on_and_kv(page) -> None:
    _assert_leon_on(page)
    _assert_leon_kv_separated(page)
    _assert_leon_on_terms_details(page)


def _assert_setup_terms(page) -> None:
    assert page.locator('[data-leon-setup-step="terms"]').count() == 1
    assert page.locator("#leon-terms").count() == 1
    assert page.locator('#leon-terms ~ label a.ui-link[href*="leon-terms"]').count() == 1


def _assert_setup_switch_on(page) -> None:
    assert page.locator('[data-leon-setup-step="switch_on"]').count() == 1



def test_phase4_leon_management_and_setup_layout_lint(go_web, go_cookie):
    apt = go_web["apartment_id"]
    leon = f"/apartments/{apt}/leon"
    setup = f"/apartments/{apt}/leon/setup"
    all_findings: list = []
    with psycopg.connect(go_web["database_url"]) as conn, conn.cursor() as cur:
        cur.execute(
            "UPDATE apartment SET guide_published = FALSE, leon_enabled = 0, leon_terms_version = NULL, leon_terms_accepted_at = NULL, leon_terms_accepted_by = NULL WHERE id = %s",
            (apt,),
        )
        conn.commit()
        all_findings.extend(
            lint_go_paths(
                go_web,
                {"leon-off": leon},
                go_cookie,
                shot_labels={"leon-off": "leon-off"},
                after={"leon-off": _assert_leon_kv_separated},
            )
        )
        _leon_seed_live_guide(cur, apt)
        cur.execute(
            """UPDATE apartment SET leon_enabled = 1, leon_terms_version = %s,
               leon_terms_accepted_at = '2026-01-01T00:00:00+00:00',
               leon_terms_accepted_by = (SELECT owner_user_id FROM apartment WHERE id = %s)
               WHERE id = %s""",
            (LEON_TERMS_VERSION, apt, apt),
        )
        conn.commit()
        cur.execute(
            "SELECT leon_terms_version, leon_terms_accepted_at FROM apartment WHERE id = %s",
            (apt,),
        )
        row = cur.fetchone()
        assert row and row[0] == LEON_TERMS_VERSION and row[1], "leon-on fixture terms not seeded"
        all_findings.extend(
            lint_go_paths(
                go_web,
                {"leon-on": leon},
                go_cookie,
                shot_labels={"leon-on": "leon-on"},
                after={"leon-on": _assert_leon_on_and_kv},
            )
        )
        cur.execute(
            "UPDATE apartment SET guide_published = FALSE, leon_enabled = 0 WHERE id = %s",
            (apt,),
        )
        conn.commit()
        all_findings.extend(
            lint_go_paths(
                go_web,
                {"leon-guide-off": leon},
                go_cookie,
                shot_labels={"leon-guide-off": "leon-guide-off"},
            )
        )
        _leon_seed_live_guide(cur, apt)
        conn.commit()
        all_findings.extend(
            lint_go_paths(
                go_web,
                {"leon-setup-guide": setup, "leon-setup-terms": f"{setup}/terms"},
                go_cookie,
                shot_labels={"leon-setup-guide": "leon-setup-guide", "leon-setup-terms": "leon-setup-terms"},
                after={"leon-setup-terms": _assert_setup_terms},
            )
        )
        cur.execute(
            "UPDATE apartment SET leon_terms_version = %s WHERE id = %s",
            (LEON_TERMS_VERSION, apt),
        )
        conn.commit()
        all_findings.extend(
            lint_go_paths(
                go_web,
                {"leon-setup-switch_on": f"{setup}/switch_on"},
                go_cookie,
                shot_labels={"leon-setup-switch_on": "leon-setup-switch_on"},
                after={"leon-setup-switch_on": _assert_setup_switch_on},
            )
        )
    assert_no_layout_findings(all_findings)

from tests.comfy_host_ux_suite import (  # noqa: E402, F401
    comfy_world,
    test_comfy_ux_all_pages_pass_layout_lint_and_capture_shots,
    test_comfy_ux_rigorous_geometry_and_design_invariants,
)
from tests.checkin_autofiling_ux_suite import (  # noqa: E402, F401
    autofiling_world,
    test_checkin_autofiling_geometry_and_tooltips,
    test_checkin_autofiling_pages_pass_layout_lint,
)
from tests.go_guest_elderly_ux_suite import (  # noqa: E402, F401
    test_go_guest_elderly_ux_flow_geometry_and_a11y,
)
from tests.go_guest_claim_passport_suite import (  # noqa: E402, F401
    go_guest_web,
    test_go_guest_claim_turnstile_magic_link_and_passport_upload,
)


def test_property_settings_hub_and_subpages_pass_layout_lint(go_web, go_cookie):
    apt = go_web["apartment_id"]
    paths = {
        "prop-settings-hub": f"/apartments/{apt}?view=settings",
        "prop-settings-basics": f"/apartments/{apt}?view=settings&section=basics",
        "prop-settings-messages": f"/apartments/{apt}?view=settings&section=messages",
        "prop-settings-police": f"/apartments/{apt}?view=settings&section=police",
        "prop-settings-autopilot": f"/apartments/{apt}?view=settings&section=autopilot",
        "prop-settings-calendars": f"/apartments/{apt}?view=settings&section=calendars",
        "prop-settings-fee": f"/apartments/{apt}?view=settings&section=fee",
        "prop-settings-lock": f"/apartments/{apt}?view=settings&section=lock",
        "prop-settings-guide": f"/apartments/{apt}?view=settings&section=guide",
    }
    findings = lint_go_paths(go_web, paths, go_cookie, shot_labels={k: k for k in paths})
    assert_no_layout_findings(findings)

