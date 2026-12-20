# 2177: UX facelift, core host and public pages (Batches 4 and 5)

Status: review
Depends on: none | Base commit: cursor/ux-facelift-core-public-16af | Branch: cursor/ux-facelift-core-public-16af
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix the verified P0/P1 layout issues on stay fees, house book, cleaning, admin PMS health, login and the public marketing and legal pages. The fixes make the pages line up on the left edge, stop clipping tables and lists, and let comparison tables scroll on 390 px instead of squashing cells.

## 2. Context

- Rules: AGENTS.md hard rules 6, 7, 9 and 10. Light mode only. Template, CSS or guest-page change needs browser and geometry tests with 0 skipped, plus a 390 px screenshot per changed page.
- Do not edit `static/list-filter-compact.css` or `go/internal/hostweb/layout/shell.html`. The centred month row comes from `list-filter-compact.css`, so it is overridden in `static/app2.css`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `static/app2.css` | Edit | Left-align the stay-fee month row, clean `.fee-step-issues` list, housebook trigger shape, cleaning form left edge, shares row layout, login lang toggle gap |
| `static/landing.css` | Edit | Horizontal scroll on `.pricing-compare-wrap`, min-width on `.pricing-compare` |
| `go/internal/web/pmsweb/templates/admin_pms.tmpl` | Edit | Add `scroll-x` class to the connected-workspaces table wrapper |
| `docs/tasks/2177-ux-facelift-core-and-public.md` | Add | This brief |
| `docs/tasks/2177-report.md` | Add | Report |
| `static/app.css` | Edit (part 2) | `.legal-toc ol` list reset |
| `go/internal/web/public/catalog_pages.json` | Edit (part 2) | Rename `/cenik` duplicate tile heading |
| `go/internal/web/public/testdata/pages/pricing-*.html` | Edit (part 2) | Golden update for the heading rename |

No other file may change.

## 4. Steps

1. Append scoped rules to `static/app2.css` and `static/landing.css` (see the commit diff).
2. Add `scroll-x` to the admin PMS table wrapper in `admin_pms.tmpl`.
3. Run the Go tests for the listed packages and `scripts/context_lint.py`.
4. Commit on `cursor/ux-facelift-core-public-16af`. Do not push.

## 5. Do not touch

- `static/list-filter-compact.css`, `go/internal/hostweb/layout/shell.html`.
- Other worktrees, and the `main` branch.
- No new dependency. No schema change. No new personal-data field.

## 6. Commands

- `cd /tmp/wt-2177/go && UBYHOST_TEST_DATABASE_URL="postgresql://postgres:postgres@127.0.0.1:5432/postgres" go test ./internal/web/stayfees/... ./internal/web/housebook/... ./internal/web/cleaning/... ./internal/web/pmsweb/... ./internal/web/auth/... ./internal/web/public/... 2>&1 | tail -30`
- `cd /tmp/wt-2177 && python3 scripts/context_lint.py 2>&1 | tail -20`

## 7. Acceptance

- [ ] Go tests for the listed packages pass.
- [ ] `context_lint.py` exits 0.
- [x] Golden HTML changed only for the `/cenik` tile heading rename (`testdata/pages/pricing-*.html`, 11 files).
- [ ] Browser and geometry tests with 0 skipped, and 390 px screenshots per changed page: not run in this session (see report).

## 8. Stop and ask

Stop if a file outside section 3 needs a change, or if a test fails twice.

## 9. Report

See `docs/tasks/2177-report.md`.
