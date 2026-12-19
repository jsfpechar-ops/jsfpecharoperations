# 2170 report

Status: review

## Files changed
- `docs/tasks/2170-prod-css-confirm-undo-polish.md` — Status: in-progress → review
- `go/internal/hostweb/layout/shell.html` — `app2.css?v=20261219-ux-polish1`, both `list-filter-compact.css?v=20261219-ux-polish1`; `#confirm-dialog` actions now `.confirm-dialog-actions`: Delete first (`ui-btn ui-btn-danger`, submit, `data-confirm-proceed`), Cancel second (`ui-btn ui-btn-secondary`, `data-confirm-cancel`); data attributes unchanged
- `go/internal/hostweb/layout/layout_test.go` — line 600 expected `app2.css` URL bumped
- `go/internal/hostweb/layout/testdata/*.html` — 9 golden files updated (CSS URLs + confirm-dialog block, translations preserved)
- `static/app2.css` — `.prop-strip.prop-strip-v2` → `margin:0 0 18px;max-width:720px`; `.toast-undo` → 44px pill (radius 999px, hover) + ≤767px full-width rules; v2 `dialog.admin-dialog` card/backdrop/actions styles appended
- `static/list-filter-compact.css` — `:has(.feedback-card-icon)::before { display:none }`; ≤1023px toast `width:100%;max-width:420px`
- `docs/tasks/2170-report.md` — this report

Commits `2170 step 1`…`2170 step 5`, `2170 step 8` on `task/2170-prod-css-confirm-undo-polish`.

## Commands
- `cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30` → `ok github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout 0.436s` (steps 3 and 6)
- `python3 scripts/context_lint.py 2>&1 | tail -30` → `context lint: OK`, exit 0 (only pre-existing cross-brief WARNs)
- Browser lint + screenshots: NOT RUN — sandbox has no Playwright module, no Chromium, no PostgreSQL (`UBYHOST_TEST_DATABASE_URL` unset); the harness needs a live Go server + seeded DB. CI runs `tests/test_go_pages_layout_lint_browser.py`.

## §7 acceptance
- [x] `shell.html` references `app2.css?v=20261219-ux-polish1` and `list-filter-compact.css?v=20261219-ux-polish1` (grep + golden tests)
- [ ] `.prop-strip.prop-strip-v2` flush-left at 1280/1600px — CSS edited, visual check left to CI/owner
- [ ] `#confirm-dialog` rounded v2 card, Delete first / Cancel second — markup+CSS edited, visual check left to CI/owner
- [ ] Archive toast single icon + full-width 44px pill Undo at 390px — CSS edited, visual check left to CI/owner
- [x] `go test` PASS; `context_lint.py` exit 0

## Deviations
First session stopped at the 25-tool-call cap after step 5 (report was `blocked`); owner then asked to finish. Steps 6–8 done except browser lint/screenshots, which cannot run in this sandbox (no Playwright, no PostgreSQL). All anchors found; no test failed; no file outside §3 changed. PR UI checklist left unticked — browser gate not run here; must pass in CI and be ticked from real screenshots before merge.

## Questions
None.

## Owner steps left
1. Run the UX gate (or rely on CI): `PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs` (0 skipped) and take 390/768/1280 screenshots per `docs/tasks/1820-go-page-screenshot-parity-tool.md` §6; tick the PR UI checklist from what you see.
2. Check the screenshots (Property Hub, confirm dialog, archive Undo toast), then merge via `scripts/merge-pr-on-green.sh` when CI is green.
