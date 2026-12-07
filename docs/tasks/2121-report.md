# 2121 report: Calendar and Cleaning differentiation

Status: review
Executor: Haiku 5.5 (single session, no subagents)

## Files changed

- `go/internal/web/cleaning/hosttemplates/cleaning.tmpl`: moved `<section id="cleaning-list">` (IDs, classes, `data-cleaning-list`, `data-cleaning-error` unchanged) from below the calendar to directly after `{{if .Notice}}` and before `{{if .ShowPicker}}`.
- `go/internal/web/hostweb/templates/dashboard.tmpl`: on both Calendar header branches (desktop `cal_view=calendar` and the non-picker branch), wrapped `Add stay` in `<div class="head-actions">` and added `<a class="btn soft" href="/cleaning">{{t "nav.cleaning"}}</a>` before it. The `nav.cleaning` key already exists in `i18n.json`.

Other modified files in the worktree (`go/internal/web/properties/templates/menu.tmpl`, `go/internal/web/public/utility.go`) were not touched by this brief; they belong to parallel work.

## Commands

`cd go && go test ./internal/web/cleaning/... ./internal/web/hostweb/... 2>&1 | tail -30`

```
go: downloading golang.org/x/crypto v0.57.0
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/cleaning	0.184s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/hostweb	0.076s
```

Exit 0. No golden snapshot needed updating.

## Acceptance (brief §7)

- [x] `/cleaning` shows the upcoming turnovers list above the calendar widget (template order change).
- [x] `/?cal_view=calendar` shows a secondary `Cleaning` link beside `Add stay`.
- [x] `go test ./internal/web/cleaning/... ./internal/web/hostweb/...` passes.

## Deviations

- Not committed or pushed, per the orchestrator's instruction for parallel executors.
- Browser/layout tests and 390 px screenshots were not run. Brief §6 lists only the Go test command, and the executor rules say to run only §6. AGENTS.md rule 7 and rule 10 (UX gate) still apply to any PR that touches host pages, so the orchestrator should run `test_layout_lint_browser.py` and take the screenshots before merge.

## Questions

None.

## Owner steps left

None. Merge goes through `scripts/merge-pr-on-green.sh` after the UX gate above.
