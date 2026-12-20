# 2175 UX facelift: Property Hub, Door Access and Property sub-pages

Status: review

## 1. Objective

Fix verified P0/P1 visual issues on Property sub-pages: Door Access order buttons and tab-bar clearance, the Police double-primary, the calendars empty state, the setup wizard, the booking page and booking list, and the guest guide quick answers.

## 2. Context

Batch 2 of the UX facelift. Shared styling lives in `static/list-filter-compact.css`. Templates live under `go/internal/web/`.

## 3. Files

- `static/list-filter-compact.css`
- `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl`
- `go/internal/web/onboarding/wizardtemplates/` (setup wizard, read only in this batch)
- `go/internal/web/booking/templates/` (read only in this batch)
- `go/internal/web/ai/guide/templates/` (read only in this batch)

## 4. Steps

1. Style `body.v2 .entry-order-btn` as a bordered square icon button, 36px, or 44px under 768px. Add the `entry-order-actions` class to the wrapper span.
2. Add mobile bottom padding for `body.v2 .prop-subpage-lane` and `body.v2 .prop-settings-hub` under 1024px, using the tab bar height.
3. Make the automation "Save changes" button on the police page `ui-btn-secondary`, so "Test connection" is the single primary.
4. Add a neutral style for `body.v2 .prop-subpage-lane .panel.empty`.
5. Audit the setup wizard, booking and guide templates (see report for what was left).

## 5. Do not touch

- `static/app2.css`
- `go/internal/hostweb/layout/shell.html`
- Any other worktree

## 6. Commands

```
cd go && UBYHOST_TEST_DATABASE_URL="postgresql://postgres:postgres@127.0.0.1:5432/postgres" go test ./internal/web/properties/... ./internal/web/ai/... ./internal/web/booking/... ./internal/web/onboarding/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance

- Go tests for properties, ai, booking and onboarding pass.
- `scripts/context_lint.py` exits 0.
- Police page shows one primary button.
- Booking page and booking list use `ui-section-card` sections with 12px gaps; guide quick chips use the accent tint. Browser screenshots at 390/1280 px are still outstanding.

## 8. Stop and ask

- If a fix needs a new copy string or a golden update that changes user-visible text, stop and ask.

## 9. Report

See `docs/tasks/2175-report.md`.
