# 2158 — Mews-Grade Multi-Property Calendar (`/calendar`) & Tabbed Pricing (`/calendar/pricing`)

Status: review
Branch: `cursor/channex-ultra-redesign-2a8e`

## 1. Objective
Fix wrong nav highlight (`Nav: "calendar"`), fix broken click+drag day selection, scale `/calendar` cleanly to 20+ properties with collapsible categories and a slide-over ARI drawer, and refactor `/calendar/pricing` into 3 clean tabs.

## 2. Context
Live Playwright audit with 18 properties showed `/calendar` highlighted Properties, date headers wrapped onto 3 lines, clicking/dragging days gave zero visual highlight and updated an off-screen non-sticky form, and `/calendar/pricing` was 5,196px tall.

## 3. Files
- `go/internal/web/pmscal/{deps.go,pricing_handlers.go,store.go,timeline.go,page.go,i18n.json,delegated_pricing_read_pg_test.go}`
- `go/internal/web/pmscal/templates/{calendar.tmpl,pricing.tmpl}`
- `static/pms-calendar.css`
- `static/pms-calendar.js`

## 4. Steps
1. Set `Nav: "calendar"` on `/calendar` and `/calendar/pricing`.
2. Add sticky 1-line weekday+day headers, weekend shading, today accent, collapsible Space Category groups, search/category filter toolbar, and channel-colored stay bars with floating popovers.
3. Move `#pmscal-ari` to a slide-over drawer opened by click/drag day selection (with `.is-selected` highlight, property name, date range, and night count) and fix mobile day taps.
4. Split `/calendar/pricing` into `?tab=categories|plans|rules` with a compact assignment table that stacks into cards on `<768px`.

## 5. Do not touch
`go/internal/web/pmsweb/*`, `go/internal/web/inbox/*`, `go/internal/hostweb/layout/*`, `static/pms-channels.css`, `static/pms-inbox.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL=... go test -count=1 ./internal/web/pmscal/... 2>&1 | tail -30`

## 7. Acceptance
All `pmscal` Go + Postgres tests pass with 0 skipped, `test_ultra_pages_layout_lint_browser.py` passes with 0 findings at 390/768/1280px, and Playwright click+drag selects cells and opens the ARI drawer.

## 8. Stop and ask
Stop if any raw hex/px or layout-lint finding remains.

## 9. Report
Write `docs/tasks/2158-report.md`.
