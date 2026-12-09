# 2155 Report — Leon Settings, Workspace-Default Guide & Automated OTA Journey (Phase M1b)

## Files changed
- `go/internal/web/inbox/settings.go`, `templates/inbox_settings.tmpl`
- `go/internal/pms/channex/messaging.go`, `go/internal/pms/journey.go`, `go/internal/pms/journey_pg_test.go`
- `go/cmd/ubyhost-web/register_web_inbox.go`, `go/cmd/ubyhost-web/register_pms.go`
- `tests/test_ultra_inbox_browser.py`

## Verification
- `go test -race -count=1 ./internal/pms/... ./internal/web/inbox/... ./cmd/ubyhost-web/...` against real Postgres 17: PASS.
- `tests/test_ultra_inbox_browser.py` (`tests/layout_lint.js` at `390/768/1280 px`): PASS (0 findings), all 9 screenshots visually inspected.
- `python3 scripts/context_lint.py`: OK.

## Acceptance
- [x] All settings CRUD, cross-tenant 404, and CSRF checks pass.
- [x] Automated OTA welcome + T-24h reminder proven idempotent against real Postgres 17.
- [x] UX gate passed and visually inspected at 390/768/1280 px.
