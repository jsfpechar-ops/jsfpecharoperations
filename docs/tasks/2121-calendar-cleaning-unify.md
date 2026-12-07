# 2121: Differentiate Calendar and Cleaning cleanly (Cleaning toggle on Calendar + list-first Cleaning page)

Status: review
Depends on: 2130 | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Make Calendar (`/?cal_view=calendar`) and Cleaning (`/cleaning`) feel distinct rather than duplicated: put the upcoming cleanings list first on `/cleaning` (above the calendar) with a clear link to Calendar, and add a subtle "Cleanings" pill link in the Calendar header so hosts can jump directly to turnovers/cleaner shares.

## 2. Context

In `go/internal/web/cleaning/hosttemplates/cleaning.tmpl`, the full `{{template "host_calendar" .}}` currently renders above `<section id="cleaning-list" ...>`, making `/cleaning` look nearly identical to `/?cal_view=calendar` above the fold.

In `go/internal/web/hostweb/templates/dashboard.tmpl` (lines 23 and 37), the Calendar header currently shows only the `Add stay` button.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/cleaning/hosttemplates/cleaning.tmpl` | edit | Move `<section id="cleaning-list">` above the calendar block so `/cleaning` opens immediately on upcoming turnovers + cleaner actions, with the calendar below as a secondary reference |
| `go/internal/web/hostweb/templates/dashboard.tmpl` | edit | Add a quiet secondary link button to `/cleaning` next to `Add stay` in the Calendar page header (`cal_view=calendar`) |

No other file may change (unless a Go golden test for `cleaning` or `dashboard` needs updating — update only matching golden/test assertions if directly affected).

## 4. Steps

1. Read `go/internal/web/cleaning/hosttemplates/cleaning.tmpl` (52 lines) and move `<section id="cleaning-list" ...>...</section>` right above `{{if .ShowPicker}}` (after `{{if .Notice}}...{{end}}`), keeping all IDs, classes, `data-cleaning-list`, and `data-cleaning-error` attributes intact.
2. Read lines 1–45 of `go/internal/web/hostweb/templates/dashboard.tmpl` and add a quiet secondary link `<a class="btn soft" href="/cleaning">{{t "nav.cleaning"}}</a>` in a compact `.head-actions` wrapper beside `Add stay` on the Calendar page headers (lines 23 and 37).
3. Run Go tests for `cleaning` and `hostweb` packages and update any golden snapshot only if it specifically asserts the old element order.

## 5. Do not touch

- Do not remove `/cleaning` routes, cleaner share links, or `dashboard-calendar.js` cleaning mode.
- Do not touch `App/` Python templates unless parity tests require it.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/cleaning/... ./internal/web/hostweb/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `/cleaning` shows the upcoming turnovers list above the calendar widget.
- [ ] `/?cal_view=calendar` shows a secondary `Cleaning` link beside `Add stay`.
- [ ] `go test ./internal/web/cleaning/... ./internal/web/hostweb/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2121-report.md` (<= 600 tokens) and set `Status: review`.
