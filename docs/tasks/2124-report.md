# 2124 report: toast revamp

Status: review

## Files changed

- `App/app/static/comfy-polish.css`: appended the floating `body.v2 .toast-stack` (bottom-right desktop, above tabbar on `max-width: 1023px`), compact elevated `.toast[data-toast-kind]` card, status dot via `::before`, success/info/warning/error variants, close button, entrance animation (reduced-motion off).
- `docs/tasks/2124-comfy-toast-revamp.md`: `Status: review`.
- `docs/tasks/2124-report.md`: this file.

Not changed: `go/internal/hostweb/layout/layout.go` (see Deviations).

Not committed or pushed (per the run instruction; the orchestrator commits). Other modified files in the worktree (`cleaning.tmpl`, `dashboard.tmpl`, `menu.tmpl`, `public/utility.go`) belong to parallel executors and were not touched by me.

## Commands

- `cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30`
  ```
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout	0.239s
  ```

## Acceptance (§7)

- [x] `.toast-stack` floats fixed bottom-right / above tabbar. Written in CSS; not browser-verified.
- [x] `.toast` is a compact light elevated card with no thick left border. Written in CSS; not browser-verified.
- [x] Error toasts (`.err` / `data-toast-kind="error"`) have red tint (`#fef2f2`, `#fecaca`, `#991b1b`).
- [x] `go test ./internal/hostweb/layout/...` passes.

## Deviations

- Step 2 gave two conflicting `background` values (dark then light). Used the light card, per Hard rule 6 (light mode only).
- Selectors use `body.v2 .toast-stack .toast[data-toast-kind]` (specificity 0,4,1) instead of `body.v2 .toast`. `host.css` sets `border-left: 4px` at 0,4,0, so the brief's selector would have lost and the thick bar would have stayed.
- No check glyph (markup has no icon slot). Status is a colored 8px dot via `::before`, so no markup change.
- Step 3 skipped. The edit and read hooks block `go/internal/hostweb/layout/layout.go` (970 lines), so `FlashKind` stays `"info"`. Per the brief's fallback, both `info` and `success` are styled in CSS.

## Questions

- `comfy-polish.css` is loaded only by the comfy-styled pages (stays list, dashboard, cleaning, stay detail). The host shell that renders `shell.html` loads `app2.css`, and I found no reference to `comfy-polish.css` there. If the host flash toast does not load it, this change will not reach the "Marked as paid." toast. Please confirm which pages render `shell.html` with `comfy-polish.css`.

## Owner or orchestrator steps left

- Run `App/tests/test_layout_lint_browser.py` and the geometry tests for the changed pages, with 0 skipped (`-rs`). Hard rule 7 requires this for CSS changes; the brief's §6 did not include it.
- Take 390 px screenshots of the changed pages and note what was seen per page (Hard rule 10).
- Decide on the `FlashKind` default change (`"info"` to `"success"` in `layout.go:834`) in a separate brief, if wanted.
- Commit and push the changes.
