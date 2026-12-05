# 2104 Report: Havel Copilot UX unification

## Files changed
- `App/app/static/havel.js` — route Enter (no Shift/composing) in `#havel-message` through `form.requestSubmit()` with fallback to `send()`.
- `App/app/static/havel-copilot.css` — hide `.havel-fab` on desktop (`>= 1024px`) when a sidebar launcher exists; hide `.side-havel` when `[data-havel-side-trigger]` exists; hide `[data-havel-topics]` inside `.havel-copilot-drawer` across all viewports; keep `gap: var(--space-4, 16px)` on `.havel-quick-actions`.
- `App/app/templates/base.html`, `go/internal/hostweb/layout/shell.html`, `go/internal/hostweb/layout/testdata/*.html` — bump `havel.js?v=` and `havel-copilot.css?v=` to `20261203-2104`.
- `App/tests/static_versions.json` — regenerated via `tests/test_static_versions.py --write`.
- `App/tests/test_havel_browser.py`, `App/tests/test_havel_copilot_browser.py` — assert single desktop launcher, `.havel-fab` hidden at `1280px` and visible at `390px`, `[data-havel-topics]` hidden inside `.havel-copilot-drawer` on all viewports, Enter submits to `/havel/stream` (never legacy `POST /havel`), and legacy 5-topic flow works on `/havel`.

## Verification commands
- `cd App && .venv/bin/python -m pytest tests/test_static_versions.py tests/test_havel_browser.py tests/test_havel_copilot_browser.py -q -rs --tb=short` -> `14 passed, 0 skipped`
- `cd App && .venv/bin/python -m pytest tests/test_layout_lint_browser.py -q -rs --tb=short` -> `passed, 0 skipped, 0 layout-lint findings`
- `cd go && go test ./internal/hostweb/layout/...` -> `ok github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout`
- `python3 scripts/context_lint.py` -> `context lint: OK`

## Acceptance criteria (§7)
- [x] Pressing Enter in `#havel-message` submits to `/havel/stream` (never legacy `POST /havel`).
- [x] Desktop (`1280px`) shows exactly one Havel launcher (left sidebar) and hides `.havel-fab`.
- [x] Mobile (`390px`) shows `.havel-fab`.
- [x] Opening `.havel-copilot-drawer` shows only the 4 Copilot quick-action chips (5 legacy FAQ boxes hidden).
- [x] All §6 tests pass with 0 skipped and 0 layout-lint findings.

## Screenshots inspected (UX gate #10)
- `390px` (`/opt/cursor/artifacts/havel-copilot-390.png`): bottom sheet opens cleanly, only 4 Copilot chips with 16px gap, legacy FAQ boxes hidden, context pill and pinned composer aligned, no horizontal overflow.
- `768px` (`/opt/cursor/artifacts/havel-copilot-768.png`): right slide-over drawer clears bottom `nav.tabs`, only 4 Copilot chips visible, no clipping.
- `1280px` (`/opt/cursor/artifacts/havel-copilot-1280.png`): single left sidebar launcher (`Ask Havel` + `Ctrl J`), `.havel-fab` and duplicate `.side-havel` hidden, right docked drawer shows 4 clean chips and pinned composer.

## Deviations
- Branch is `cursor/2104-havel-ux-unification-9332`.
- Kept `.side-havel` in `shell.html` as no-JS/fallback and hid it via CSS `:has([data-havel-side-trigger])` when the JS copilot trigger is injected.
- Orchestrator review caught `[data-havel-topics] { display: none; }` placed inside `@media (min-width: 1024px)` and moved it to apply across all viewports.
