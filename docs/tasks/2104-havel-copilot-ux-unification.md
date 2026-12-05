# 2104: Havel Copilot UX unification — single launcher, clean 4-chip drawer, and Enter-key routing

Status: blocked
Depends on: none | Base commit: 48078a18b | Branch: cursor/2104-havel-ux-unification-6ff9
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Make Havel Copilot usable and visually clean on desktop and mobile:
1. Route pressing **Enter** (without Shift) in `#havel-message` through `form.requestSubmit()` so `havel-copilot.js` sends to `/havel/stream` instead of legacy `havel.js` calling `POST /havel` directly.
2. Show **one** Havel launcher per viewport (left sidebar on desktop `>= 1024px`, floating bottom-right FAB on `< 1024px`) — eliminating the duplicate left + right launchers.
3. Show **only** the 4 Copilot quick-action chips inside `.havel-copilot-drawer` (hiding the 5 legacy FAQ topic cards) while keeping `16px` (`var(--space-4)`) chip spacing for layout lint.
4. Update the two legacy Havel Playwright tests (`test_havel_browser.py`, `test_havel_copilot_browser.py`) and bump static cache keys (`shell.js`, `havel-copilot.css`).

## 2. Context

Run locally with `ALLOW_FULL_READ=1` because `go/internal/hostweb/layout/shell.html` (573 lines) and `App/app/static/havel.js` (434 lines) exceed the 350-line read guard.

Hard rules: Light mode only (#6), browser & geometry tests green with 0 skipped (#7), never push to `main` (#8), UX gate 390/768/1280 screenshots (#10).

Exact anchors (verify verbatim; if not found, STOP §8):
- `App/app/static/havel.js:298-303`: `ta.addEventListener("keydown", function (event) {` calling `send();`
- `App/app/static/havel-copilot.css:35`: `/* Desktop docked right split-drawer (>= 1024px) */`
- `App/app/static/havel-copilot.css:160`: `.host-workspace .havel-quick-actions { display: flex; flex-wrap: wrap; gap: var(--space-4, 16px); margin-top: var(--space-4, 16px); }`
- `App/tests/test_havel_browser.py:74-83`: `launcher = page.locator("[data-havel-fab]")`
- `App/tests/test_havel_copilot_browser.py:30`: `side_btn = page.locator("[data-havel-side-trigger]")`

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/app/static/havel.js` | edit | On Enter (no Shift/composing) inside `#havel-message`, call `form.requestSubmit()` when available instead of private `send()` so `havel-copilot.js` intercepts submit for `/havel/stream` |
| `App/app/static/havel-copilot.css` | edit | Hide `.havel-fab` on desktop (`>= 1024px`) when sidebar launcher exists; hide `[data-havel-topics]` inside `.havel-copilot-drawer`; keep `gap: var(--space-4, 16px)` on `.havel-quick-actions` |
| `App/app/templates/base.html` | edit | Bump `havel.js?v=`, `havel-copilot.css?v=` to `20261203-2104` |
| `go/internal/hostweb/layout/shell.html` | edit | Bump `havel.js?v=`, `havel-copilot.css?v=` to `20261203-2104`; remove duplicate `.side-havel` if `[data-havel-side-trigger]` is kept (or keep one single sidebar launcher) |
| `go/internal/hostweb/layout/testdata/*.html` | edit | Update golden cache keys to `20261203-2104` |
| `App/tests/static_versions.json` | edit | Regenerate via `.venv/bin/python tests/test_static_versions.py --write` |
| `App/tests/test_havel_browser.py` | edit | Open desktop drawer via the single desktop sidebar launcher; assert legacy 5-topic flow on `/havel` page |
| `App/tests/test_havel_copilot_browser.py` | edit | Assert single desktop launcher visible, `.havel-fab` hidden on `1280px`, and `[data-havel-topics]` hidden inside drawer |

No other file may change.

## 4. Steps

1. **`App/app/static/havel.js` — route Enter through `form.requestSubmit()`.**
   - In the `#havel-message` `keydown` listener (line 298), replace `send();` with:
     ```js
     var f = ta.closest && ta.closest("[data-havel-form]");
     if (f && typeof f.requestSubmit === "function") f.requestSubmit();
     else send();
     ```
2. **`App/app/static/havel-copilot.css` — single launcher + clean 4-chip drawer.**
   - Inside `@media (min-width: 1024px)`:
     - Hide `.havel-fab` when a sidebar launcher is present: `body.host-workspace:has(.side-havel, [data-havel-side-trigger]) .havel-fab { display: none !important; }`.
     - If both `.side-havel` and `.havel-side-trigger` exist, hide `.side-havel` so `[data-havel-side-trigger]` with the `Ctrl J / ⌘ J` badge is the single desktop launcher.
   - Hide the 5 legacy FAQ topic cards inside `.havel-copilot-drawer`:
     `body.host-workspace .havel-dialog.havel-copilot-drawer [data-havel-topics] { display: none; }`
   - Keep `.havel-quick-actions` gap at `var(--space-4, 16px)` (required by `test_layout_lint_browser.py`).
3. **Bump static cache keys & regenerate manifest.**
   - Update `havel.js?v=20261203-2104` and `havel-copilot.css?v=20261203-2104` in `App/app/templates/base.html`, `go/internal/hostweb/layout/shell.html`, and `go/internal/hostweb/layout/testdata/*.html`.
   - Run: `cd App && .venv/bin/python tests/test_static_versions.py --write`.
4. **Update Playwright tests (`test_havel_browser.py`, `test_havel_copilot_browser.py`).**
   - Update `test_havel_browser.py` so desktop (`1280px`) opens the drawer via `[data-havel-side-trigger]` and tests legacy topics on `/havel` (where `.havel-copilot-drawer` is not active).
   - Update `test_havel_copilot_browser.py` to assert `.havel-fab` is hidden at `1280px` and `[data-havel-topics]` is hidden inside `#havel-sheet[open]`.
   - Capture 390/768/1280 screenshots and inspect them per UX gate (#10).

## 5. Do not touch

- No changes to Go AI gateway, MCP, database migrations, or Python backend routes.

## 6. Commands

```bash
cd App && .venv/bin/python -m pytest tests/test_static_versions.py tests/test_havel_browser.py tests/test_havel_copilot_browser.py tests/test_layout_lint_browser.py -q -rs --tb=short 2>&1 | tail -30
cd go && go test ./internal/hostweb/layout/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] Pressing Enter in `#havel-message` submits to `/havel/stream` (never legacy `POST /havel`).
- [ ] Desktop (`1280px`) shows exactly one Havel launcher (left sidebar) and hides `.havel-fab`.
- [ ] Mobile (`390px`) shows `.havel-fab`.
- [ ] Opening `.havel-copilot-drawer` shows only the 4 Copilot quick-action chips (5 legacy FAQ boxes hidden).
- [ ] All §6 tests pass with 0 skipped and 0 layout-lint findings.

## 8. Stop and ask

- Any anchor not found verbatim in §2.
- Any test fails twice after one fix attempt.
- Token or tool-call checkpoint reached (commit current step, set `Status: blocked`).

## 9. Report

Write `docs/tasks/2104-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, 390/768/1280 screenshots inspected, deviations, owner steps. Set `Status: review`.
