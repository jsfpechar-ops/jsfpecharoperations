# 2164: Property Settings Facelift (Phase 2) — Basics, Messages & Guest Links, and Guest Guide Sub-Pages

Status: replaced — shipped in commit 0753d23b9 (briefs 2163-2166)
Depends on: 2163 | Branch: cursor/2164-property-settings-basics-messages-guide
Executor: Haiku 5.5

## 1. Objective

Facelift the first three property-content sub-pages (`section=basics`, `section=messages`, and `section=guide`) inside the Airbnb-style drill-down shell from 2163 so each page follows `docs/design/design-system.md` (narrow 720 px column, single-level `ui-section-card`s, one Save per form, 44 px phone inputs, fine print moved into inline `?` help tips, zero inline `style=""`).

## 2. Context

- Depends on 2163's hub and `?view=settings&section=<slug>` routing.
- Design rules: `docs/design/design-system.md` Rules 1–10 and §5b; `docs/design/pages/properties.md`.
- Preserve all existing form field names, POST endpoints (`/apartments/{id}`, `/apartments/{id}/regenerate-pin`, `/apartments/{id}/regenerate-link`, guest guide POSTs), CSRF tokens, and no-JS submission behavior.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl` | edit | Facelift `section=basics` (identity, check-in/out times, address, business entity, notes), `section=messages` (guest link, PIN/link actions, guest message template), and `section=guide` (guest guide status, editor/link, preview). Remove nested boxes/accordions and fine-print paragraphs; move explanations into inline `?` help tips. |
| `go/internal/web/properties/apartmentdetail/i18n.json`, `i18n_keys.txt` | edit | Add/clean any `cs`, `en`, `vi` keys needed for clean labels and `?` help tips (no em dashes). |
| `static/app2.css` | edit | Shared tokenized styles for property sub-page cards, `field_pair` at >=768 px, single-column phone inputs (44 px), and secondary action rows (Copy/Regenerate). |
| `go/internal/web/properties/apartment_detail_test.go`, `apartment_update_test.go` | edit | Verify `section=basics`, `section=messages`, `section=guide` render cleanly and POST saves return to the active sub-page with validation errors shown under fields. |

## 4. Steps

1. **Basics (`section=basics`):** Group into clean single-level `ui-section-card` blocks inside one form (`property-settings-form`) with one bottom Save button: Property name & business entity (with `?` help tip), Check-in / Check-out (`field_pair` on >=768 px, stacked on phone), Address (street+number, city+postcode, country), and Notes. Ensure `return_to` returns to `?view=settings&section=basics`.
2. **Messages & Guest links (`section=messages`):** Present the guest registration link and PIN in a clean `ui-section-card` (`ui-kv` rows with Copy and Regenerate secondary actions, destructive/regenerate behind confirm) and the message template form with one Save button. Move descriptive prose into inline `?` help tips.
3. **Guest guide (`section=guide`):** Present live status badge, guide preview/share row, and guide configuration inside clean single-level `ui-section-card`s with one Save button and no nested boxes.
4. Remove any remaining inline `style=""` attributes and dead accordion classes from these three sections.
5. Run Go tests and Chromium layout lint + 390/768/1280 screenshots for all three sub-pages.

## 5. Do not touch

- Do not alter `section=police`, `section=fee`, `section=calendars`, `section=lock`, or `section=autopilot`.
- Do not change database schema, RÚIAN address validation logic, or guest registration link URL structure.

## 6. Commands

```bash
cd go && gofmt -l ./internal/web/properties/... && go vet ./internal/web/properties/... && go test ./internal/web/properties/... -count=1 2>&1 | tail -30
PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `section=basics`, `section=messages`, and `section=guide` each render as focused 720 px single-column sub-pages with `airbnb-header` back link, single-level `ui-section-card`s, and one Save per form.
- [ ] Zero inline `style=""`, zero fine-print blocks (moved to inline `?` help tips), 44 px phone touch targets, no horizontal overflow at 390/768/1280 px.
- [ ] Saving each form without JS preserves values, shows 422 field errors under inputs, and redirects back to the same sub-page.
- [ ] All `go/internal/web/properties/...` tests and `test_go_pages_layout_lint_browser.py` pass with 0 skipped; 390/768/1280 screenshots inspected and noted in PR.

## 8. Stop and ask

- If any POST handler hardcodes a redirect to an old `#anchor` that breaks tests, check before changing the handler.
- If any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2164-report.md` with per-viewport (390/768/1280) visual notes for `basics`, `messages`, and `guide`.
