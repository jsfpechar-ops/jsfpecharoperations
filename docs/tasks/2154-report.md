# 2154 Report — Enterprise Inbox Core (Phase M1a)

## Files changed
- `migrations_pg/00039_pms_inbox_m1.sql`
- `go/internal/statemachine/tables.go`, `tables_test.go`
- `go/internal/hostweb/gate.go`
- `go/internal/hostweb/layout/layout.go`, `shell.html`, `layout_inbox_badge_test.go`
- `go/internal/web/inbox/{stay_context,broker,autodraft,drafter_gw,ingest,store,deps,handlers,view}.go`, `templates/inbox.tmpl`, `i18n.json`, `inbox_test.go`, `m1_pg_test.go`
- `static/pms-inbox.css`, `static/pms-inbox.js`

## Verification
- `go test -race -count=1 ./internal/hostweb/... ./internal/web/inbox/... ./internal/statemachine/...` against real Postgres 17: PASS.
- `tests/test_ultra_inbox_browser.py` (`tests/layout_lint.js` at `390/768/1280 px`): 0 findings, all screenshots visually inspected.

## Acceptance
- [x] All SQL paths proven on real Postgres 17 under `-race`.
- [x] UX gate passed and visually inspected at 390/768/1280 px.
