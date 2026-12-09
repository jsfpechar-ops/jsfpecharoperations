# 2161 report: Mews-grade calendar visual overhaul

Status: review
Branch: `cursor/channex-ultra-polish-2a8e` (not committed, per owner instruction)

## Files changed
- `go/internal/web/pmscal/templates/calendar.tmpl`: banner for the unconnected notice (`pmscal-banner`, secondary connect button); toolbar split into start (nav `‹` / Today / `›`, bold `dd.mm.yyyy - dd.mm.yyyy` range) and end (search with `aria-label` + `placeholder`, category select, Edit rates); group head gets a CSS chevron; unpriced cells and month-list days render `-` (`pmscal-none`) instead of `0`.
- `go/internal/web/pmscal/page.go`: range labels use `02.01.2006` (no English month names).
- `static/pms-calendar.css`: `.pmscal` capped at 1440 px; banner and `pmscal-none` styles; toolbar flex row (space-between); search max 14 rem; sticky header on `--canvas` with `--border` rule; Today = circular `--brand` badge on the day number only, column tint `--brand-soft` (red top borders removed); `--border` gridlines; hover `--surface-hover`; drag-select `.is-selected` in `--brand-soft` / `--brand`; bar radius `--radius-sm`; group head left-aligned with chevron on the right; `.pmscal-switch` hidden at 1024 px and up.

Not changed: `static/pms-calendar.js` (no selector changes were needed), `layout/*`, `pmsweb/*`, `inbox/*`, `pms-channels.css`, `pms-inbox.*`.

## Commands
`cd go && UBYHOST_TEST_DATABASE_URL="postgresql://ubyhost:ubyhost@127.0.0.1:5432/postgres" go test -count=1 ./internal/web/pmscal/... 2>&1 | tail -30`

```
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmscal	1.671s
```

With `-v`: 21 `--- PASS`, 0 `SKIP`, 0 `FAIL`.

## Brief section 7 checklist
- [x] pmscal Go and Postgres tests pass, 0 skipped
- [x] Invariant tests (`checkNoRawStyling`, one `ui-btn-primary` max, CS+EN parity, no `<style>` / `style=`, no raw hex, no em or en dash) pass
- [x] No `"0"` in unpriced cells (shows `-`)
- [x] No English months in the range label
- [x] Container capped at 1440 px
- [ ] Browser / layout-lint and 390/768/1280 screenshots: NOT run (not in the brief's §6 command set; no browser run was done in this session)
- [ ] Click and drag day selection checked in a browser: NOT verified (JS unchanged, `.is-selected` class kept)

## Deviations
- Unconnected link keeps the per-apartment route `/apartments/{id}/channels` (the one that connects this apartment) instead of the brief's `/channels` hub.
- The search field uses `aria-label` and `placeholder` with the existing `pmscal.timeline.search.label` key, so no new i18n keys were needed.
- Nav arrows are `‹` / `›` with the existing Prev/Next keys as `aria-label`.
- Range separator is ASCII ` - ` (the brief's example), not a dash character.

## Questions
- Should the unconnected button point to `/channels` as the brief says, or stay per-apartment (current)?

## Owner steps left
- Browser and screenshot pass at 390 / 768 / 1280 for `/calendar`, and `test_layout_lint_browser.py`, before merge (AGENTS.md rule 10).
