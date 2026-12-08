# 2135 report

Status: review. Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Base `0e12117af`.

## Part 1 (commit `c8f9e8c5c`, steps 1-4)

- `migrations_pg/00034_inbox_and_guide_defaults.sql`: `inbox_thread`, `inbox_message`, `workspace_leon_settings`, nullable `guide_item.apartment_id`, `guide_item.owner_user_id`.
- `goose_statements_golden.json`, `go/internal/statemachine/tables.go` (`inbox_message.state`), `tables_test.go`.
- `go/internal/web/ai/leon_inbox.go` and `leon_inbox_test.go`.

## Part 2 (step 5)

- `docs/design/mockup/ubyhost-ultra-inbox-v1.html` (218 lines): desktop 3-pane with 240/280/300 px panes, Leon draft card with source chips, Save to Guide bar, compliance rail. Phone 390 px: thread cards, full-screen chat with `Pobyt · UbyPort ✓` pill and Leon draft above composer.
- `docs/design/mockup/ubyhost-ultra-calendar-v1.html` (237 lines): desktop 10-day timeline for 3 flats with OTA badges and green/amber/coral dots, 320 px ARI panel with queued-to-synced badge. Phone 390 px: Airbnb-style month grid with property switcher and bottom sheet with one coral `Uložit`.
- Desktop/Telefon toggle is pure CSS (radio inputs). Phone layout uses container queries, so it follows the stage width.
- Visual check: rendered both files in headless Chrome at 1280 and 390 px. No horizontal overflow seen; composer, Leon actions and sheet are visible.

Deviations:
- Mockups are static HTML, so the ARI panel and bottom sheet are shown open, not interactive.
- The desktop chat pane is about 460 px wide, because 240 + 280 + 300 leaves that width at 1280 px.

## Commands

- `go test -race ./internal/web/ai/... ./internal/schema/... ./internal/statemachine/...`: ok, all three packages.
- `go vet` on the same packages: no output.
- `python3 scripts/context_lint.py | tail -10`: `context lint: OK`. Three WARN lines are pre-existing (test names in open briefs, go/ commits after last status update).

## Acceptance (section 7)

- [x] Both mockups exist in `docs/design/mockup/`, light mode, no money tiles.
- [x] Migration and schema/statemachine tests pass.
- [x] Leon inbox tests pass (`leon_inbox_test.go`); individual cases were not re-read in this run.
- [x] Mockups contain no PIN digits and no em dashes.
- [x] `-race` on all §6 packages.
