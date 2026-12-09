# Brief 2144 — Fix `dashboard.sync_calendars` i18n, CSRF on sync form, and Calendar/Dashboard Sync buttons

Status: done

## 1. Objective
Fix the raw `dashboard.sync_calendars` i18n key rendered on the Calendars page, include `_csrf` inside `syncCalendarsButton`, expose the Sync calendars button on Calendar (`/?cal_view=auto`) and Dashboard (`/`) when `FeedCount > 0`, and add a progressive-enhancement loading state to prevent double-submit.

## 2. Context
`syncCalendarsButton` in `go/internal/hostweb/layout/macros_components.go` calls `c.t("dashboard.sync_calendars")`, which was omitted from `go/internal/hostweb/layout/i18n.json` (and `i18n_keys.txt`). The translations already existed in `go/internal/palette/i18n.json`. A repo-wide scan confirmed no other missing `cs`/`en` keys in Go templates or layout macros.

## 3. Files
- `go/internal/hostweb/layout/i18n.json`
- `go/internal/hostweb/layout/i18n_keys.txt`
- `go/internal/hostweb/layout/macros_components.go`
- `go/internal/hostweb/layout/sync_button_test.go`
- `go/internal/web/hostweb/templates/dashboard.tmpl`
- `go/internal/web/hostweb/dashboard_sync_test.go`
- `static/app.js`
- `static/comfy-dashboard.css`

## 4. Steps
1. Add `"dashboard.sync_calendars"` (`cs`: `"Aktualizovat kalendáře"`, `en`: `"Update calendars"`, `vi`: `"Cập nhật lịch"`) to `go/internal/hostweb/layout/i18n.json` and `go/internal/hostweb/layout/i18n_keys.txt`.
2. Emit `<input type="hidden" name="_csrf" value="...">` inside `syncCalendarsButton` in `go/internal/hostweb/layout/macros_components.go`.
3. Add `sync_calendars_button` to Calendar (`/?cal_view=auto`) and Dashboard (`/`) headers in `go/internal/web/hostweb/templates/dashboard.tmpl` when `$d.FeedCount > 0`.
4. Add `.sync-cta-form` double-submit guard in `static/app.js` and responsive/spin rules in `static/comfy-dashboard.css`.
5. Add unit tests in `go/internal/hostweb/layout/sync_button_test.go` and `go/internal/web/hostweb/dashboard_sync_test.go`.

## 5. Do not touch
- `go/internal/hostweb/layout/shell.html` (pinned by 9 unrelated golden HTML fixtures).
- Unrelated templates or iCal sync internals (handled in Brief 2145).

## 6. Commands
- `cd go && go test ./internal/hostweb/... ./internal/web/hostweb/... ./internal/web/properties/... -count=1 | tail -30`
- `pytest tests/test_go_pages_layout_lint_browser.py -k test_go_host_pages_pass_the_layout_lint -q --tb=short | tail -30`

## 7. Acceptance
- `dashboard.sync_calendars` resolves in `cs`, `en`, and `vi`; raw key never renders.
- `syncCalendarsButton` emits `_csrf`.
- Dashboard, Calendar, and Property Calendars render `Update calendars` cleanly at 390/768/1280px with 0 layout-lint findings.

## 8. Stop and ask
If any unrelated golden fixture changes or requires layout redesign.

## 9. Report
Write `docs/tasks/2144-report.md`.
