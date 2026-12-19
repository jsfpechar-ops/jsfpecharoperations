# 2170 report

Status: blocked

## Files changed
- `docs/tasks/2170-prod-css-confirm-undo-polish.md` — Status: in-progress (step 1)
- `go/internal/hostweb/layout/shell.html` — `app2.css?v=20261219-ux-polish1`, both `list-filter-compact.css?v=20261219-ux-polish1`; `#confirm-dialog` actions now `.confirm-dialog-actions` with Delete first (`ui-btn ui-btn-danger`, submit, `data-confirm-proceed`) and Cancel second (`ui-btn ui-btn-secondary`, `data-confirm-cancel`); data attributes unchanged
- `go/internal/hostweb/layout/layout_test.go` — line 600 expected `app2.css` URL bumped
- `go/internal/hostweb/layout/testdata/*.html` — 9 golden files updated (CSS URLs + confirm-dialog block, translations preserved)
- `static/app2.css` — `.prop-strip.prop-strip-v2` now `margin:0 0 18px;max-width:720px`; `.toast-undo` replaced with 44px pill (border, radius 999px, hover) + ≤767px full-width form/button rules; v2 `dialog.admin-dialog` card/backdrop/actions styles appended at end
- `static/list-filter-compact.css` — `:has(.feedback-card-icon)::before { display:none }` after the `::before` dot rule; ≤1023px toast `width:100%;max-width:420px` inside the existing media query

Commits `2170 step 1`…`2170 step 5` on `task/2170-prod-css-confirm-undo-polish` (local only, not pushed).

## Commands
- `cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30` (step 3), last lines:
  ```
  go: downloading google.golang.org/genproto/googleapis/api v0.0.0-20261202194610-22e8acf14972
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout	0.436s
  ```
- `python3 scripts/context_lint.py` — NOT RUN (stop condition)

## §7 acceptance
- [x] `shell.html` references `app2.css?v=20261219-ux-polish1` and `list-filter-compact.css?v=20261219-ux-polish1` (grep-verified; golden tests pass)
- [ ] `.prop-strip.prop-strip-v2` flush-left with `.prop-settings-hub` at 1280/1600px — CSS edited, NOT visually verified
- [ ] `#confirm-dialog` rounded v2 card, Delete first / Cancel second — markup+CSS edited, NOT visually verified
- [ ] Archive toast single icon + full-width 44px pill Undo at 390px — CSS edited, NOT visually verified
- [ ] `go test` PASS; `context_lint.py` NOT RUN

## Deviations
Done: steps 1 to 5. Left: steps 6 to 8. Stop condition (§8): 25-tool-call cap reached. Browser lint, 390/768/1280 screenshots, context_lint, Status: review and the draft PR are not done. No excerpt was missing; no test failed; no file outside §3 was changed.

## Questions
None.

## Owner steps left
1. Fresh session continues: step 6 (Playwright layout lint, 0 skipped; inspect 390/768/1280 screenshots of Property Hub, confirm dialog, archive Undo toast), step 7 (`python3 scripts/context_lint.py`), step 8 (set Status: review, update this report, push branch and open draft PR).
2. Owner: check 390px and 1280px screenshots in the PR, then merge via `scripts/merge-pr-on-green.sh` when CI is green.
