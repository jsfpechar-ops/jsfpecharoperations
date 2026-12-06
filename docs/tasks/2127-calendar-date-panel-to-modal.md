# 2127: Convert Calendar date-action side panel (Add stay / Add cleaning) into a centered modal

Status: todo
Depends on: none | Base commit: b19ed4762 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Move the calendar's date/range action panel (`14 Dec – 16 Dec` -> `Add cleaning` / `Add stay`) from a fixed right-side drawer to a centered modal dialog so it never collides with the Havel AI right-side drawer, never covers the Sunday column or top-right header buttons, and stays open cleanly when Havel is toggled.

## 2. Context

- Currently on desktop (`>= 768px`), `App/app/static/dashboard-calendar.css` styles `[data-cal-day-dialog]` / `.cal-panel` as a right-docked side panel, which occupies the exact same right edge as the Havel AI copilot drawer (`#havel-sheet`), causing Havel to cover/dismiss it and clipping the Sunday column of the calendar.
- Reserve the right-side drawer exclusively for **Havel AI**, and render calendar date actions (`Add stay`, `Add cleaning`, day list) as a centered modal card (`max-width: 440px`, light-mode elevated surface, subtle backdrop, Escape & click-outside to close).

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/dashboard-calendar.css` | edit | Change desktop `[data-cal-day-dialog]` / `.cal-panel` positioning from right-side drawer to centered modal (`position: fixed; inset: auto; top: 50%; left: 50%; transform: translate(-50%, -50%); width: min(440px, calc(100vw - 32px)); max-height: 80dvh; border-radius: 18px;`) with clean backdrop and z-index coordinated with Havel |
| `App/app/static/dashboard-calendar.js` | edit (if needed) | Ensure opening Havel (`data-sheet-open="havel-sheet"`) does not cancel/dismiss an active calendar modal or selection |

No other file may change.

## 4. Steps

1. Grep `App/app/static/dashboard-calendar.css` for `data-cal-day-dialog` and `.cal-panel` to locate the desktop right-drawer rules (requires `ALLOW_FULL_READ=1` since `dashboard-calendar.css` is > 350 lines).
2. Convert the desktop (`>= 768px`) `[data-cal-day-dialog]` / `.cal-panel` rules to a centered modal card with rounded corners (`18px`), elevated shadow, and light-mode surface. Keep mobile (`< 768px`) bottom-sheet behavior intact.
3. Verify in `App/app/static/dashboard-calendar.js` and `App/app/static/havel-copilot.js` that opening Havel does not close `[data-cal-day-dialog]`.
4. Run calendar browser tests and capture 390/768/1280 screenshots.

## 5. Do not touch

- Do not move Havel AI out of the right-side drawer.
- Keep Light mode only, no new dependencies.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/App && .venv/bin/python -m pytest tests/test_dashboard_calendar.py -q --tb=short -x 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Selecting dates on Calendar or Cleaning opens a centered modal card (not a right-side drawer).
- [ ] Sunday column and top-right header buttons stay unobscured.
- [ ] Opening Havel AI on the right side does not hide or conflict with the Add stay / Add cleaning modal.
- [ ] Calendar tests pass.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2127-report.md` (<= 600 tokens) and set `Status: review`.
