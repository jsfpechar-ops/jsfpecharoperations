# Report 2146: sync calendars i18n, CSRF, and buttons

Status: review (UX gate not run, see Deviations)

## Files changed (uncommitted working tree)

- `go/internal/hostweb/layout/i18n.json`: `dashboard.sync_calendars` in cs, en, vi.
- `go/internal/hostweb/layout/i18n_keys.txt`: key added after `dashboard.last_synced`.
- `go/internal/hostweb/layout/macros_components.go`: `syncCalendarsButton` emits `<input type="hidden" name="_csrf" value="...">` (escaped with `esc(c.csrf)`).
- `go/internal/web/hostweb/templates/dashboard.tmpl`:
  - Calendar mobile index header: sync in a `.head-actions` wrapper when `FeedCount`.
  - Calendar desktop picker and property header (two places): sync before "Add stay" when `FeedCount`.
  - Dashboard header: `.head-actions.dash-actions` wraps sync (when `FeedCount`) and "Add stay".
  - Dashboard empty state: no sync button. The header sync already covers it, so the duplicate was removed.
  - `comfy-dashboard.css` cache version bumped to `20261209-sync2146`.
- `static/app.js`: submit listener on `.sync-cta-form` disables `.sync-btn`, sets `aria-busy`, adds `is-syncing`. `pageshow` and `turbo:before-cache` re-enable it.
- `static/comfy-dashboard.css`:
  - `.sync-btn.is-syncing svg` spin, off under `prefers-reduced-motion`. `@keyframes spin` added (none existed).
  - Phone (<=1023px): 44px min-height for `.head-actions` buttons, centred action rows on the calendar index and dashboard headers, and the dashboard "Add stay" stays hidden on phones as before.
  - Phone calendar `.head-actions:not(.dash-actions)`: `.sync-cta`, `.sync-cta-form` and `.sync-btn` are `width: 100%` and centred, so Cleaning, Update calendars and Add stay match width.
- New tests: `go/internal/hostweb/layout/sync_button_test.go`, `go/internal/web/hostweb/dashboard_sync_test.go`. The Dashboard cases with `FeedCount > 0` assert exactly 1 sync form.

No golden fixture contained the sync form, so no golden files changed.

## Tests

Command: `cd go && go test ./internal/hostweb/... ./internal/web/hostweb/... ./internal/web/properties/... -count=1`

Result: all packages `ok` (`internal/hostweb`, `internal/hostweb/layout`, `internal/web/hostweb`, `internal/web/properties`). `gofmt -l` reports nothing for the edited packages.

Two first-run failures in my own tests were fixed earlier:
- `i18n_keys.txt` is generated and holds `#` comments and `prefix.*` wildcards, so the test skips those lines.
- The dashboard template renders the welcome view with no apartments, so the test fixture adds one.

## Deviations

- Not committed or pushed, and no PR opened, because you asked for the working tree only.
- `.ov-head > .btn { display:none }` (<=1023px) would stop hiding "Add stay" once it is wrapped. I kept the old phone behaviour with the `dash-actions` class.
- The listener is in `static/app.js`, which `shell.html` loads on every page. `host.js` only loads with `ShowNav`.
- `app.js?v=` in `shell.html` is NOT bumped. Nine golden files in `go/internal/hostweb/layout/testdata/` pin `app.js?v=20261205-menu-sweep1`, and `go/internal/web/booking/templates/shell.tmpl` pins it too. Bumping it would churn many unrelated goldens, so it was left alone.
- Not run: `test_layout_lint_browser.py` and new 390/768/1280 screenshots (AGENTS rules 7 and 10). CSS was checked by reading the rules, not in a browser. The Playwright pass you mention is not reflected here.
- The working tree also has changes I did not make, in `go/internal/web/hostweb/dashboard.go`, `go/internal/scheduler/`, `go/internal/web/auth/`, `go/internal/ical/bgsync*.go`, `deploy/lightsail/.env.example`, `docs/ENVIRONMENT.md` and `docs/tasks/2145-report.md`. They look like another brief running in the same repo, so I left them alone. They are not part of this brief and are not covered by the test results above.

## Owner steps left

1. Bump `app.js?v=` in `go/internal/hostweb/layout/shell.html` and regenerate the nine pinned goldens (a separate change), so cached clients get the double-submit guard.
2. Run the browser layout gate and take the 390/768/1280 screenshots for the Calendar and Dashboard pages before merging.
