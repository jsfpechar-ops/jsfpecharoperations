# Report 2176: Settings v2 parity (Batch 3)

Status: review

## Files changed

- `go/internal/webhooks/templates/webhooks_settings.tmpl`
- `go/internal/briefing/templates/morning_brief.tmpl`
- `go/internal/briefing/i18n.json`
- `go/internal/mcp/templates/mcp_settings.tmpl`
- `go/internal/web/settings/templates/settings.tmpl`
- `go/internal/web/settings/i18n.json`
- `go/internal/web/settings/settings_test.go`
- `docs/tasks/2176-ux-facelift-settings-v2.md`
- `docs/tasks/2176-report.md`

## Test results

- `go test ./internal/webhooks/... ./internal/briefing/... ./internal/mcp/...`: ok.
- `go test ./internal/web/settings/...`: first run failed on one codelist assertion (expected, markup changed); updated the assertion; rerun ok.
- `python3 scripts/context_lint.py`: `context lint: OK`.

## Not done in this pass

- Browser geometry tests and 390/768/1280 screenshots were not run. The UX gate (`test_layout_lint_browser.py`) must run before merge.
- No push and no PR, per the brief.
