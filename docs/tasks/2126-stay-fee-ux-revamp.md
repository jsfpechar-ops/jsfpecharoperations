# 2126: Stay fee UX revamp (Filters pill, property settings link, calm in-progress banner, collapsed guest exemptions & manual adjustments)

Status: review
Depends on: none | Base commit: b19ed4762 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix the major UX pain points on `/stay-fees` and `/stay-fees/{id}`:
1. Make the `Filters` toggle look unmistakably clickable (pill button with icon + chevron, not bare text).
2. Point the top-right settings button on `/stay-fees` directly to the property's stay fee settings (when 1 property) instead of generic `/settings/account#settings-stay-fee-emails`.
3. Show a calm informational title when the only blocker is `stay_fees.issue.period_running` (not "Fix before saving"), and add an action button inside `Payment to the council` when payment details are missing.
4. Collapse per-guest exemption controls (`stayfees.decision`) behind a clean `<details>` pill on normal liable rows, replace the confusing `e.g. ZTP/P card checked...` `<select>` placeholder with `"Select exemption reason…"`, and collapse `Adjust calculation` behind a clean disclosure with a 4-column desktop grid.

## 2. Context

- `go/internal/web/stayfees/pagetemplates/_filter.tmpl` line 38: `<summary class="ui-btn ui-btn-quiet list-filter-more-toggle">{{t "host.filter.filters"}}</summary>`
- `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl` line 16: `<a class="btn ghost" href="/settings/account#settings-stay-fee-emails">{{t "stay_fees.list.email_change"}}</a>`
- `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl`:
  - Lines 5–24: `stayfees.decision` renders `<select name="reason">`, `<input name="reason_reference">`, and `Exempt` / `Charge` buttons openly on every guest row.
  - Lines 70–85: `fee-blockers` always renders `{{t "stay_fees.blockers.title"}}` ("Fix before saving") even when `.Issues` is only `["stay_fees.issue.period_running"]`.
  - Lines 150–195: `#payment` shows `Payment details missing` without a link to `{{.SettingsURL}}`.
  - Lines 256–300: `#fee-adjust` renders the manual adjustment form wide open on every open period.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/stayfees/pagetemplates/_filter.tmpl` | edit | Add `sliders-horizontal` + `chevron-down` icons and pill class to `list-filter-more-toggle` |
| `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl` | edit | When `eq (len .Rows) 1`, point the header settings button to `(index .Rows 0).SetURL` with label `{{t "stay_fees.pay.add_account"}}` or `{{t "nav.settings"}}` (stay fee settings); otherwise link to `/apartments` |
| `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl` | edit | Calm title when only `period_running`; add `{{.SettingsURL}}` button in `#payment` when `not .Pay`; wrap `stayfees.decision` in `<details class="fee-decision-toggle">` (open only when `$line.Review`); wrap `#fee-adjust` form in `<details class="fee-adjust-details">` |
| `go/internal/web/stayfees/page_i18n.json` | edit | Update `stay_fees.decision.reason_placeholder` in `en`/`cs`/`vi` from `"e.g. ZTP/P card checked; registered in this municipality"` to a clean select prompt (`"Select exemption reason…"` / `"Vyberte důvod osvobození…"` / `"Chọn lý do miễn…"`) |
| `App/app/static/list-filter-compact.css` | edit | Style `.list-filter-more-toggle` as a crisp bordered pill button, `.fee-decision-toggle` compact disclosure, `.fee-adjust-details` & 4-col `.fee-adjust-grid` |

No other file may change unless a unit test in `go/internal/web/stayfees/` directly asserts the updated HTML/copy (update only those test assertions if needed).

## 4. Steps

1. In `go/internal/web/stayfees/pagetemplates/_filter.tmpl`:
   - Change line 38 to:
     ```html
     <summary class="ui-btn ui-btn-secondary ui-btn-compact list-filter-more-toggle">{{icon "sliders-horizontal" 14}}<span>{{t "host.filter.filters"}}</span>{{icon "chevron-down" 14}}</summary>
     ```
2. In `go/internal/web/stayfees/pagetemplates/stay_fees.tmpl`:
   - On line 16, replace the bare `/settings/account#settings-stay-fee-emails` link in `.stays-head-actions` so that if `eq (len .Rows) 1` it links to `(index .Rows 0).SetURL` (property stay fee settings), and otherwise links to `/apartments` (keep the email reminder link inside `#fee-list-email` on line 10 intact!).
3. In `go/internal/web/stayfees/pagetemplates/stay_fee_detail.tmpl`:
   - In `#fee-blockers` (line 72): if `and (eq (len .Issues) 1) (eq (index .Issues 0) "stay_fees.issue.period_running")`, add class `is-info` on `#fee-blockers` and render `{{t "stay_fees.status.waiting"}}` (e.g. "In progress") instead of `{{t "stay_fees.blockers.title"}}` ("Fix before saving"). (Check `page_i18n.json` for the exact key for "In progress" first!)
   - In `#payment` (around line 193): when `not .Pay`, render a compact secondary link button `<a class="ui-btn ui-btn-secondary ui-btn-compact" href="{{.SettingsURL}}">{{t "stay_fees.pay.add_account"}}</a>` right after the footnote or inside the payment section.
   - In `stayfees.decision` (lines 5–24): wrap the `<form class="fee-decision">` in `<details class="fee-decision-toggle"{{if $line.Review}} open{{end}}><summary class="ui-btn ui-btn-quiet ui-btn-compact fee-decision-summary">{{if $line.HasDecision}}{{t "common.edit"}}{{else}}{{t "stay_fees.decision.exempt"}}{{end}}</summary>...</details>` (check `page_i18n.json` for exact existing keys — only use keys that exist in `page_i18n.json`!). Also hide the `reason_reference` input unless the host opens/needs it or give it a quieter optional style (keeping `name="reason_reference"` in the form so POST parity stays 100% intact).
   - In `#fee-adjust` (lines 257–300): wrap the warning + `<form class="fee-adjust-form">` in `<details class="fee-adjust-details"><summary class="ui-btn ui-btn-secondary ui-btn-compact fee-adjust-summary">{{t "stay_fees.adjust.title"}}</summary>...</details>` so it stays tucked away until needed.
4. In `go/internal/web/stayfees/page_i18n.json`:
   - Update `stay_fees.decision.reason_placeholder` in `en`, `cs`, and `vi` to a clean select prompt (`"Select exemption reason…"` / `"Vyberte důvod osvobození…"` / `"Chọn lý do miễn…"`).
5. In `App/app/static/list-filter-compact.css`:
   - Add crisp comfy light-mode styling for `.list-filter-more-toggle` (pill button with icon + chevron + hover), `.fee-decision-toggle` / `.fee-decision-summary`, `.fee-adjust-details` / `.fee-adjust-grid` (4 columns on desktop `>= 768px`, clean single-row alignment, `fee-adjust-reason` spanning full width).
6. Run `cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/stayfees/... 2>&1 | tail -30` and fix any test assertion directly affected by the template/copy improvements.

## 5. Do not touch

- Do not remove exemption reasons or manual adjustment POST handlers (Czech Act 565/1990 Coll. requires recording exemption reasons and adjustments remain needed for edge cases).
- Keep Light mode only, no new dependencies.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/stayfees/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `Filters` renders as a clearly clickable bordered pill button with icon and chevron.
- [ ] Header settings button on `/stay-fees` links directly to the property's stay fee settings when 1 property exists.
- [ ] An in-progress month shows a calm informational heading instead of "Fix before saving".
- [ ] `Payment to the council` includes a direct button to `{{.SettingsURL}}` when payment details are missing.
- [ ] Per-guest exemption controls are collapsed behind a clean `Exempt` button on normal liable rows, and `reason_placeholder` is a proper select prompt.
- [ ] `Adjust calculation` is collapsed behind a clean disclosure with a 4-column desktop grid.
- [ ] `go test ./internal/web/stayfees/...` passes.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2126-report.md` (<= 600 tokens) and set `Status: review`.
