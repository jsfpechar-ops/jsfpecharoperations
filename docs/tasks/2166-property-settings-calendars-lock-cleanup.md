# 2166: Property Settings Facelift (Phase 4) — Calendars, Door Access & Codes, Cleanup & Design Docs

Status: replaced — shipped in commit 0753d23b9 (briefs 2163-2166)
Depends on: 2163, 2164, 2165 | Branch: cursor/2166-property-settings-calendars-lock-cleanup
Executor: Haiku 5.5

## 1. Objective

Complete the Property Settings facelift by upgrading the final two sub-pages — **Calendars** (`section=calendars`) and **Door access & codes** (`section=lock`) — removing obsolete stacked-accordion CSS/markup from `apartment_detail.tmpl` and `static/app2.css`, and updating `docs/design/pages/properties.md` to reflect the new Airbnb-style hub + 8 focused sub-pages.

## 2. Context

- Depends on 2163–2165 so all 8 sections are on the new architecture before removing legacy accordion CSS.
- Design rules: `docs/design/design-system.md` Rules 1–10 and §5b; `docs/design/pages/properties.md`.
- Preserve all calendar feed sync/add/delete POSTs, PMS channels link (`HasPMS`), TTLock smart-lock setup/share/check/remove flows (destructive actions behind confirm), and manual door-code + entry-code add/replace/preview flows without JS.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl` | edit | Facelift `section=calendars` (connected feeds list, Sync calendars action, Connect new calendar card, Channels link when PMS enabled) and `section=lock` (manual door code, smart locks connection/share/list, entry codes list + add/replace/preview). Remove leftover `<details class="prop-sec">` accordion markup. |
| `go/internal/web/properties/apartmentdetail/i18n.json`, `i18n_keys.txt` | edit | Keep `cs`, `en`, `vi` keys clean and aligned (no em dashes). |
| `static/app2.css` | edit | Tokenized styles for calendar feed rows (stacked cards on phone, clean rows on >=768 px), smart-lock & entry-code cards; prune dead `.prop-sec` accordion CSS no longer used anywhere. |
| `docs/design/pages/properties.md` | edit | Document the Airbnb-style 8-row Property Settings hub and focused `?view=settings&section=<slug>` sub-pages. |
| `go/internal/web/properties/apartment_detail_test.go`, `misc_test.go`, `sync_test.go` | edit | Verify `section=calendars`, `section=lock`, `/smart-locks` redirects, and calendar sync `return_to` all pass cleanly. |

## 4. Steps

1. **Calendars (`section=calendars`):**
   - Connected feeds card (`ui-section-card`): clean feed rows showing channel/name, status badge (green synced / coral error / grey idle), last-synced timestamp, and Remove action behind confirm. Header action row holds `Sync calendars` (secondary) and `Add calendar` (primary when empty, secondary when feeds exist).
   - Connect calendar form card with single primary button, `return_to` -> `?view=settings&section=calendars`.
   - Preserve `?view=bookings#calendars` deep links so calendar banners and sync buttons continue working.
2. **Door access & codes (`section=lock`):**
   - Clean single-level `ui-section-card`s for: (a) Manual door code + check-in/out window, (b) Smart locks (Connect / Share / Check connection / Connected locks list, following the one-primary-per-state rule in `docs/design/pages/properties.md`), and (c) Entry codes (list, Add/Replace form, preview). Remove nested card borders and inline styles.
3. **Cleanup:** Grep for unused `.prop-sec` CSS rules across the repo; remove only rules confirmed dead.
4. **Docs:** Update the `Property detail` section of `docs/design/pages/properties.md` to match the final hub + 8 sub-pages layout.
5. Run Go tests, `test_go_pages_layout_lint_browser.py` across the hub and all 8 sub-pages at 390/768/1280 px, and `context_lint.py`.

## 5. Do not touch

- Do not touch `go/internal/doorcodes/`, `go/internal/calendar/`, or TTLock API logic.
- Do not change `/smart-locks` redirect security checks (`safeTrustReturn` / owner scoping).

## 6. Commands

```bash
cd go && gofmt -l ./internal/web/properties/... && go vet ./internal/web/properties/... && go test ./internal/web/properties/... -count=1 2>&1 | tail -30
PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `section=calendars` and `section=lock` render as clean 720 px single-column sub-pages with `airbnb-header` back links, single-level `ui-section-card`s, and 44 px phone touch targets.
- [ ] All calendar sync/add/remove, smart-lock connect/check/remove, and entry-code add/replace/preview flows work without JS.
- [ ] Dead `.prop-sec` accordion markup/CSS is removed; `docs/design/pages/properties.md` is updated.
- [ ] All `go/internal/web/properties/...` tests, `test_go_pages_layout_lint_browser.py` (0 skipped), and `context_lint.py` pass; 390/768/1280 screenshots of `calendars`, `lock`, and the full hub inspected and noted in PR.

## 8. Stop and ask

- If `.prop-sec` is still referenced by another page template outside `apartment_detail.tmpl`, keep the shared CSS rule and note it in the report.
- If any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2166-report.md` with per-viewport (390/768/1280) visual notes for `calendars`, `lock`, and final full-hub audit.
