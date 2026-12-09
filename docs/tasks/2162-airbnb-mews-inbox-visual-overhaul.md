# 2162 — Airbnb / Mews-Grade Inbox Visual Overhaul & Clean Empty State (`/inbox`)

Status: review
Branch: `cursor/channex-ultra-polish-2a8e`

## 1. Objective
Fix the broken `/inbox` empty state on staging (no dead grey void, no empty `Kontrola pobytu` checklist when no thread is selected), cap width at `1440px` for ultrawide monitors, and polish populated conversations to Airbnb / Mews visual quality.

## 2. Context
Live staging screenshots on an ultrawide monitor showed: (1) `/inbox` stretched to 3,100px wide, (2) when 0 threads exist, the center pane showed a thin white strip with 600px of empty grey void underneath, and (3) the right rail rendered 5 empty `Kontrola pobytu` checklist rows (`Čeká`) even with zero threads and no guest selected.

## 3. Files
- `go/internal/web/inbox/{view.go,handlers.go,i18n.json}`
- `go/internal/web/inbox/templates/inbox.tmpl`
- `static/pms-inbox.css`
- `static/pms-inbox.js`

## 4. Steps
1. **Ultrawide cap:** Cap `[data-inbox-root]` / `.inbox` at `max-width: 1440px; width: 100%;` in `static/pms-inbox.css`.
2. **Clean Empty State when 0 threads exist (`not .Threads` and `not .Active`):**
   - Do NOT render the empty 3-column grid or the empty `Kontrola pobytu` checklist rail!
   - Render a clean centered empty-state card (`.inbox-empty-card`) inside `[data-inbox-root]`: concise heading (`No guest messages yet` / `Zatím tu nejsou žádné zprávy`), 1-line subtitle explaining that Airbnb and Booking.com conversations appear here once channels are connected, and a primary `ui-btn ui-btn-primary` CTA (`Connect channels` / `Propojit kanály` -> `/channels`) plus secondary `ui-btn ui-btn-secondary` (`Inbox settings` / `Nastavení` -> `{{.SettingsHref}}`).
   - Note: if a filter (`needs_me` / `inquiries`) is active and returns 0 threads while other threads exist (or keep filter chips accessible on filtered empty), ensure the user can still switch back to `All` (`Všechny`)! Only show the full-page empty card when the workspace has 0 threads or on the default empty view, and always include a `"Show all"` link when filtered.
3. **Hide right stay rail when no thread is selected (`not .Active`):**
   - Inside `.inbox-rail`, ONLY render the `Kontrola pobytu` / stay summary when `.Active` is present! When `.Active` is nil, collapse the 3-column grid to 2 columns (`320px | minmax(0, 1fr)`) with a clean centered prompt (`Select a conversation` / `Vyberte konverzaci vlevo`) filling the full height of `.inbox-main` (no thin white strip + grey void!).
4. **Airbnb / Mews visual polish for populated chat (`static/pms-inbox.css` + `templates/inbox.tmpl`):**
   - Crisp `border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--surface); overflow: hidden;` outer frame (`320px | minmax(0, 1fr) | 300px`).
   - Soft warm `background: var(--canvas);` on `.inbox-msgs` so chat bubbles pop cleanly:
     - **Guest messages** (`.inbox-msg--guest`): left-aligned white bordered bubble (`background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-lg) var(--radius-lg) var(--radius-lg) var(--radius-xs);`).
     - **Host messages** (`.inbox-msg--host`): right-aligned dark charcoal Airbnb-style bubble (`background: var(--ink); color: var(--on-brand); border-radius: var(--radius-lg) var(--radius-lg) var(--radius-xs) var(--radius-lg);`), with muted readable timestamp.
     - **Leon messages** (`.inbox-msg--leon`): right-aligned soft indigo bubble (`background: var(--indigo-bg); border: 1px solid var(--border); color: var(--ink);`).
   - Clean `64px` sticky thread header (`.inbox-thread-head`) with avatar, guest name, OTA badge, and docked rounded bottom composer (`.inbox-composer`) with clean spacing and zero raw hex/px or `<style>`/`style=""`.
5. Keep ALL existing `inbox` Go unit & Postgres tests (SSE, composer, rail, auth, autodraft, settings) 100% green!

## 5. Do not touch
`go/internal/hostweb/layout/*`, `go/internal/web/pmsweb/*`, `go/internal/web/pmscal/*`, `static/pms-channels.css`, `static/pms-calendar.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL="postgresql://ubyhost:ubyhost@127.0.0.1:5432/postgres" go test -count=1 ./internal/web/inbox/... 2>&1 | tail -30`

## 7. Acceptance
All `inbox` Go + Postgres tests pass with 0 skipped, empty `/inbox` shows a clean centered empty state with `Connect channels` CTA and zero empty checklist rows, populated `/inbox/{id}` renders crisp Airbnb/Mews 3-pane layout capped at 1440px, and `test_ultra_pages_layout_lint_browser.py` passes at 390/768/1280px.

## 8. Stop and ask
Stop if any existing inbox test or layout-lint check fails.

## 9. Report
Write `docs/tasks/2162-report.md`.
