# 2130: Unify Calendar Week view with Month Airbnb tile and pill renderer

Status: blocked
Depends on: none | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Route Calendar Week view (`state.scale === "week"`) through the same Airbnb-style tile and `pillRow()` renderer used by Month view in `App/app/static/dashboard-calendar.js`, so Month and Week share the same stay pills, arrival initial avatar badge, half-cell geometry, and sticky weekday header.

## 2. Context

In `App/app/static/dashboard-calendar.js`:

```js
function tiles() { return !(cleaningMode && readOnly) && view() === "calendar" && state.scale === "month"; }
```

And in `range()`:

```js
    if (state.scale === "week") { const start = monday(state.date); return [start, addDays(start, 7)]; }
    if (state.scale === "year") return [state.date.slice(0, 4) + "-01-01", String(Number(state.date.slice(0, 4)) + 1) + "-01-01"];
    if (tiles()) return [monthRange(state.date)[0], monthRange(moveMonth(state.date, MONTHS - 1))[1]];
```

And in `renderCalendar()`:

```js
    const months = tiles() ? Array.from({ length: MONTHS }, (_, index) => moveMonth(state.date, index)) : [""];
```

Because `tiles()` only returned `true` for `state.scale === "month"`, switching to Week view fell back to the legacy `.cal-week-events` / `.cal-event` renderer (thin 22px bars, no `.cal-pill-avatar` initial badge, non-sticky weekday header).

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/dashboard-calendar.js` | edit | Enable `tiles()` for both `month` and `week` scales; keep multi-month scroll only for `month` (`state.scale === "month"`) |
| `App/app/static/dashboard-calendar.css` | edit | Give week-scale `.cal-week.is-dots .cal-day` a clean taller min-height on desktop (`>= 768px`) so the single week row looks intentional |

No other file may change (unless a static `?v=` cache key in templates needs bumping if a test asserts it — check first).

## 4. Steps

1. In `App/app/static/dashboard-calendar.js`:
   - Update `tiles()` to:
     ```js
     function tiles() { return !(cleaningMode && readOnly) && view() === "calendar" && (state.scale === "month" || state.scale === "week"); }
     ```
   - Update `range()` so multi-month range only applies when `tiles() && state.scale === "month"` (note `if (state.scale === "week")` already returns early before `if (tiles())`, verify it stays before it).
   - Update `renderCalendar()` so `months` is only multi-month when `tiles() && state.scale === "month"`:
     ```js
     const months = tiles() && state.scale === "month" ? Array.from({ length: MONTHS }, (_, index) => moveMonth(state.date, index)) : [""];
     ```
   - Verify `root.dataset.calScale` (or class `is-week-scale` on `body` / `.cal-week`) is set when `state.scale === "week"` so CSS can style the single week row cleanly without affecting month view.
2. In `App/app/static/dashboard-calendar.css`:
   - Add a small rule for `@media (min-width: 768px)` on `.dashboard-calendar[data-readonly="false"][data-scale="week"] .cal-week.is-dots .cal-day` (or `.cal-week.is-dots.is-week-scale .cal-day`) giving `min-height: 168px;` so Week view has balanced vertical presence while keeping identical pill height, avatar badge, and tile borders as Month view.
3. Run the calendar JS/browser tests and verify 0 failures.

## 5. Do not touch

- Do not touch `go/` backend files, migrations, or guest templates.
- Keep light mode only, no new dependencies.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/App && .venv/bin/python -m pytest tests/test_dashboard_calendar.py -q --tb=short -x 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `tiles()` returns `true` for both `month` and `week` scales on host calendar.
- [ ] Week view renders `.cal-week.is-dots` with `.cal-pills` and `.cal-pill-avatar`, matching Month view.
- [ ] `range()` still fetches a 7-day Monday–Sunday window for Week view.
- [ ] Calendar tests pass.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2130-report.md` (<= 600 tokens) and set `Status: review`.
