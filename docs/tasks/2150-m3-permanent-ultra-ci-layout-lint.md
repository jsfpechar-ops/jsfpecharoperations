# 2150: Permanent Chromium CI Coverage for ALL UbyHost Ultra Routes (Phase M3.4)

Status: done
Depends on: 2148, 2149, 2151 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Add permanent real-Chromium `tests/layout_lint.js` CI coverage (`390 / 768 / 1280 px`) for every UbyHost Ultra route (`/inbox`, `/inbox/{id}`, `/inbox/settings`, `/calendar`, `/calendar/pricing`, `/apartments/{id}/channels`, `/reviews`, `/team`, `/statements`, `/admin/pms`, and `/ultra`) in `tests/test_ultra_pages_layout_lint_browser.py` and wire it into `.github/workflows/ci.yml` (`go-layout-lint` job).

## 2. Context

`.github/workflows/ci.yml` runs `go-layout-lint` with PostgreSQL 17 and Chromium on every PR touching Go/templates/CSS.

## 3. Files

| Path | Action | What |
|---|---|---|
| `tests/test_ultra_pages_layout_lint_browser.py` | create | End-to-end seeded Chromium UX gate testing all 11 Ultra routes across 390/768/1280 px (33 viewports, 0 findings). |
| `.github/workflows/ci.yml` | edit | Add `tests/test_ultra_pages_layout_lint_browser.py` to the `go-layout-lint` pytest command. |

## 4. Steps

1. Seed realistic Ultra PMS data across Inbox, Calendar, Pricing, Channels, Reviews, Team, Statements, Admin PMS, and Public `/ultra`.
2. Run `lint_go_paths` across all 11 routes at 390/768/1280 px and assert zero findings.
3. Add the test file to `.github/workflows/ci.yml`.

## 5. Do not touch

- Do not relax any check in `tests/layout_lint.js`.

## 6. Commands

```bash
UBYHOST_REQUIRE_BROWSER=1 UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" pytest -v tests/test_ultra_pages_layout_lint_browser.py 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -10
```

## 7. Acceptance

- [x] All 11 Ultra routes pass `tests/layout_lint.js` with 0 findings across 390/768/1280 px (33 viewports).
- [x] `.github/workflows/ci.yml` runs `tests/test_ultra_pages_layout_lint_browser.py` on every PR.

## 8. Stop and ask

- Any layout-lint finding remains unresolved.

## 9. Report

Written in `docs/tasks/2150-report.md`.
