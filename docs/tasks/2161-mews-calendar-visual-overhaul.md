# 2161 — Mews-Grade Calendar Visual Overhaul (`/calendar`)

Status: review
Branch: `cursor/channex-ultra-polish-2a8e`

## 1. Objective
Upgrade `/calendar` from a raw stretched wireframe into a crisp, Mews-grade PMS timeline that looks sharp on 2560px ultrawide, 1440px laptop, and 390px mobile — in both empty/unconnected and 20-property populated states.

## 2. Context
Live staging screenshots on an ultrawide monitor showed: (1) no `max-width` cap (everything stretched 3,100px wide), (2) redundant legacy single-property switcher sitting above the desktop timeline, (3) raw unstyled `NotConnected` plain text, (4) unconnected cells showing `0` with red top borders repeated on every row, (5) `14` unit count floating in the center of the group bar, and (6) English month names (`Dec`) inside Czech UI.

## 3. Files
- `go/internal/web/pmscal/{page.go,timeline.go,i18n.json}`
- `go/internal/web/pmscal/templates/calendar.tmpl`
- `static/pms-calendar.css`
- `static/pms-calendar.js`

## 4. Steps
1. **Ultrawide cap:** Cap `.pmscal` at `max-width: 1440px; width: 100%;` in `static/pms-calendar.css`.
2. **Hide redundant desktop property switcher:** Keep `.pmscal-switch` visible ONLY below `1024px` (where the mobile vertical month list needs a property picker); hide it on desktop `>=1024px` where all properties are rows in the timeline!
3. **Styled `NotConnected` banner:** Render the unconnected notice as a clean bordered banner card (`pmscal-banner`) with text on the left and a `ui-btn ui-btn-secondary` `"Connect channels"` / `"Propojit kanály"` button linking to `/channels` on the right.
4. **One crisp Mews toolbar:** Single aligned flex row (`justify-content: space-between; align-items: center; flex-wrap: wrap; gap: var(--space-3);`) with:
   - Left: segmented `<` | `Today` | `>` button group + bold localized date range using `dd.mm.yyyy` (`09.12.2026 - 22.12.2026`, no English month names in Czech UI, no em dash!).
   - Right: compact search input (`max-width: 14rem`, accessible `aria-label` + `placeholder`, no floating label above it), category filter select (when categories exist), and `Edit rates` button.
5. **Mews-grade bordered spreadsheet grid:**
   - Wrap the timeline in one bordered card (`border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--surface); overflow: hidden;`).
   - Sticky date header (`background: var(--canvas); border-bottom: 1px solid var(--border);`): weekday + bold day number; highlight **Today** with a circular coral badge (`background: var(--brand); color: var(--on-brand); border-radius: var(--radius-pill);`) on the header day number ONLY — remove the red top border from every row's Today cell and use a subtle `var(--brand-soft)` / `var(--canvas-subtle)` column tint instead!
   - **Never display `"0"` for unpriced/unconnected nights:** in `timeline.go` / `page.go`, when price is `0`, display `"-"` (muted `--ink-faint`), never `"0"`.
   - **Group headers:** left-align title + count badge (`justify-content: flex-start; gap: var(--space-2);`) with the chevron pushed right via `margin-left: auto` so the count badge never floats in the middle of an ultrawide bar!
   - **Crisp cell gridlines & Mews reservation bars:** clean `1px solid var(--border)` column/row lines, subtle hover state (`--surface-hover`), rounded reservation bars (`border-radius: var(--radius-sm)`), and clear coral drag-select highlight (`.is-selected`).
6. Keep all existing `pmscal` invariant tests (`checkNoRawStyling`, `at most 1 ui-btn-primary`, CS+EN i18n coverage, zero `<style>` or `style=""`, tokens only) green!

## 5. Do not touch
`go/internal/hostweb/layout/*`, `go/internal/web/pmsweb/*`, `go/internal/web/inbox/*`, `static/pms-channels.css`, `static/pms-inbox.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL="postgresql://ubyhost:ubyhost@127.0.0.1:5432/postgres" go test -count=1 ./internal/web/pmscal/... 2>&1 | tail -30`

## 7. Acceptance
All `pmscal` Go + Postgres tests pass with 0 skipped, no `"0"` in unpriced cells, no English months in Czech UI, no ultrawide stretching past 1440px, and click+drag day selection still opens the ARI drawer cleanly.

## 8. Stop and ask
Stop if any invariant test or layout-lint check fails.

## 9. Report
Write `docs/tasks/2161-report.md`.
