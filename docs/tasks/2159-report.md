# 2159 Report — Airbnb/Mews Unified Inbox & Tabbed Settings

- Implemented by Haiku 5.5 + verified with live Postgres tests and Playwright walkthrough.
- Added Europe/Prague local time formatting (`display.go`), guest initials avatars, channel classes, apartment name, and 1-line last-message previews on thread rows.
- Upgraded `/inbox` and `/inbox/{id}` to a 3-pane desktop split workspace with independent scrolling, thread search, left/right chat bubbles, quick-insert guest link button, and verified mobile `<768px` hides `.inbox-list` on `/inbox/{id}`.
- Split `/inbox/settings` into `?tab=leon|journey|guide`.
- All 23 `inbox` Go + Postgres tests and `test_ultra_pages_layout_lint_browser.py` (390/768/1280px) pass with 0 findings.
