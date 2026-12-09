# 2159 — Airbnb / Mews-Grade Unified Inbox (`/inbox`, `/inbox/{id}`) & Tabbed Settings (`/inbox/settings`)

Status: review
Branch: `cursor/channex-ultra-redesign-2a8e`

## 1. Objective
Upgrade Unified Inbox to a 3-pane Airbnb/Mews messaging workspace with avatars, previews, Prague-localized timestamps, left/right chat bubbles, fixed mobile thread-vs-chat view, and 3-tab `/inbox/settings`.

## 2. Context
Live Playwright audit showed raw UTC ISO timestamps, indistinguishable left-aligned messages, no previews/avatars/search in the thread list, broken mobile `/inbox/{id}` view, and a 4,305px `/inbox/settings` page.

## 3. Files
- `go/internal/web/inbox/{display.go,view.go,store.go,settings.go,i18n.json}`
- `go/internal/web/inbox/templates/{inbox.tmpl,inbox_settings.tmpl}`
- `static/pms-inbox.css`
- `static/pms-inbox.js`

## 4. Steps
1. Format all thread and message timestamps in Europe/Prague local time (`display.go`), add guest initials, channel classes, apartment name, and 1-line last-message preview.
2. Build 3-pane desktop split workspace with independent scrolling, thread search, left/right bubbles, and quick-insert guest link button.
3. Verify mobile `<768px` hides thread list on `/inbox/{id}` so the guest chat appears immediately.
4. Split `/inbox/settings` into `?tab=leon|journey|guide`.

## 5. Do not touch
`go/internal/web/pmsweb/*`, `go/internal/web/pmscal/*`, `go/internal/hostweb/layout/*`, `static/pms-channels.css`, `static/pms-calendar.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL=... go test -count=1 ./internal/web/inbox/... 2>&1 | tail -30`

## 7. Acceptance
All `inbox` Go + Postgres tests pass with 0 skipped, `test_ultra_pages_layout_lint_browser.py` passes with 0 findings at 390/768/1280px, and Playwright confirms zero raw ISO timestamps and working mobile detail view.

## 8. Stop and ask
Stop if any SSE, composer, or scoped-manager test regresses.

## 9. Report
Write `docs/tasks/2159-report.md`.
