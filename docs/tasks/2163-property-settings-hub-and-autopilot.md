# 2163: Property Settings Facelift (Phase 1) — Airbnb-Style Hub & Drill-Down Shell + Autopilot Trust Level Sub-Page

Status: todo
Depends on: 2119 | Branch: cursor/2163-property-settings-hub-and-autopilot
Executor: Haiku 5.5

## 1. Objective

Replace the stacked 8-accordion `<details class="prop-sec">` list on `/apartments/{id}` with an Airbnb-style settings hub (`airbnb-list` / `airbnb-row` rows showing status dot, title, 1-line live summary, and chevron) that drills down into focused single-section sub-pages (`?view=settings&section=<slug>`), and deliver the first facelifted sub-page: **Autopilot trust level** (`section=autopilot`).

This also fixes the three live UI bugs in Autopilot trust level:
- Raw `common.save` key rendered on the Save button (missing from `apartmentdetail/i18n.json`).
- Inline `style=""` attributes violating `docs/design/design-system.md` Rule 2.
- Squished `<input type="radio">` on the two-line Autopilot card (`flex-shrink: 0` missing) and bottom-right help FAB overlapping the Save button on 390 px phone viewports.

## 2. Context

- Design rules: `docs/design/design-system.md` (Rules 1–10, §5b narrow 720 px column, tokens only, no inline `style=""`, 44 px phone touch targets, one Save per form, light mode only, works without JS).
- Reference pattern: `go/internal/web/settings/templates/settings.tmpl` (`airbnb-header`, `airbnb-back`, `airbnb-title`, `airbnb-list`, `airbnb-row`) styled in `static/app2.css`.
- Go-first (`AGENTS.md` Rule 11): all changes in `go/internal/web/properties/` and `static/app2.css`. No Python edits, no SQL migrations.
- Backward compatibility: existing links and redirects use `?view=settings&section=property|guests|reporting|automation|lock` and `?view=bookings`. Map legacy section slugs cleanly so zero existing links or tests break:
  - `property` -> `basics`
  - `guests` -> `messages`
  - `reporting` / `automation` -> `police`
  - `lock` -> `lock`
  - Keep `?view=settings` (no `section`) rendering the Airbnb-style hub list of all 8 sections + Archive card.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/properties/apartment_detail.go` | edit | Extend `detailSections` to 8 canonical slugs (`basics`, `messages`, `police`, `autopilot`, `calendars`, `fee`, `lock`, `guide`) + legacy alias normalization (`property`, `guests`, `reporting`, `automation`); distinguish hub (`section == ""`) vs sub-page (`section != ""`). |
| `go/internal/web/properties/trust_level.go` | edit | Default redirect target to `/apartments/{id}?view=settings&section=autopilot&trust_saved=1` while preserving `safeTrustReturn`. |
| `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl` | edit | Render the Airbnb-style 8-row hub when `section == ""`; render an `airbnb-header` back link (`← <Property name>`) + single active section when `section != ""`. Rebuild `section=autopilot` with design-system tokens, `ui-section-card`, clean radio option cards, single Save button, and proper i18n keys (no inline `style=""`). Keep the other 7 sections rendering cleanly inside the drill-down shell as a transition for 2164–2166. |
| `go/internal/web/properties/apartmentdetail/i18n.json` | edit | Add `common.save` and `property_page.trust.*` keys in `cs`, `en`, and `vi` (no em dashes). |
| `go/internal/web/properties/apartmentdetail/i18n_keys.txt` | edit | Keep key list in sync with `i18n.json`. |
| `static/app2.css` | edit | Add token-based classes for `.trust-ladder-choices`, `.trust-ladder-card` (with `flex-shrink: 0` on radio input, 44 px min tap height, `--line` / `--acc` selected state), and bottom safe-area padding on phone sub-page action rows so the help FAB never covers Save. |
| `go/internal/web/properties/apartment_detail_test.go`, `go/internal/web/properties/trust_level_test.go` | edit | Update/add tests covering the 8-row hub, `?view=settings&section=autopilot`, legacy alias routing, and `POST /apartments/{id}/trust-level` redirect. |

## 4. Steps

1. In `go/internal/web/properties/apartment_detail.go`, add canonical section slugs (`basics`, `messages`, `police`, `autopilot`, `calendars`, `fee`, `lock`, `guide`) and a helper that maps legacy slugs (`property`->`basics`, `guests`->`messages`, `reporting`->`police`, `automation`->`police`). When `?view=settings` has no `section` query param (and no explicit save error targeting a section), render the hub (`SettingsSection == ""`); when a `section` is present, render that single sub-page.
2. Update `go/internal/web/properties/trust_level.go` default redirect target to `/apartments/%d?view=settings&section=autopilot&trust_saved=1`.
3. In `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl`:
   - For the hub (`section == ""`), render the 8 sections as an Airbnb-style vertical list (`airbnb-list` / `airbnb-row`) with status dot, title, 1-line state summary, and chevron linking to `{{.Base}}?view=settings&section=<slug>`, followed by the quiet Archive card.
   - For any active sub-page (`section != ""`), render `airbnb-header` with back link to `{{.Base}}?view=settings`, section title, and only the active section's content (no stacked accordions).
   - Rebuild `section=autopilot` inside a single `ui-section-card` (`ui-page-narrow`, max 720 px) with zero inline `style=""`, clean tokenized radio cards (Manual / Assisted / Autopilot), inline `?` help tip explaining what Autopilot gates, and one Save button using `{{t "common.save"}}`.
4. Add missing `common.save` and `property_page.trust.*` keys to `go/internal/web/properties/apartmentdetail/i18n.json` (`cs`, `en`, `vi`) and `i18n_keys.txt`.
5. Add tokenized CSS rules in `static/app2.css` (no raw hex, no px margins outside tokens, `flex-shrink: 0` on radio inputs, phone bottom clearance above the help FAB).
6. Update Go tests and run layout lint + 390/768/1280 Chromium screenshots for both the hub and `section=autopilot`.

## 5. Do not touch

- Do not alter `go/internal/trustladder/` gate logic or `settings`/`audit` schema.
- Do not redesign the inner forms of the other 7 sections yet (those are 2164, 2165, 2166).
- No SQL migrations, no new dependencies.

## 6. Commands

```bash
cd go && gofmt -l ./internal/web/properties/... && go vet ./internal/web/properties/... && go test ./internal/web/properties/... -count=1 2>&1 | tail -30
PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `/apartments/{id}?view=settings` renders an Airbnb-style 8-row hub list (status dot, title, 1-line state, chevron) + Archive card, with zero accordions.
- [ ] Clicking any row opens `?view=settings&section=<slug>` with an `airbnb-header` back link to the hub; legacy `section=property|guests|reporting|automation` URLs still resolve cleanly.
- [ ] `section=autopilot` renders with zero inline `style=""`, localized Save button (no raw `common.save`), equal-sized radio circles (`flex-shrink: 0`), and Save button clear of the help FAB at 390 px.
- [ ] Works without JavaScript (`POST /apartments/{id}/trust-level` with `_csrf`).
- [ ] All `go/internal/web/properties/...` tests and `test_go_pages_layout_lint_browser.py` pass with 0 skipped; 390/768/1280 screenshots inspected and described in PR.

## 8. Stop and ask

- If any golden test in `go/internal/web/properties/testdata/` asserts the old accordion markup on `?view=settings` and needs intentional golden regeneration, confirm before regenerating.
- If any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2163-report.md` with per-viewport (390/768/1280) visual notes for the hub and Autopilot sub-page.
