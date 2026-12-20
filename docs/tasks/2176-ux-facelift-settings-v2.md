# Brief 2176: Settings v2 parity for Webhooks, Morning brief, MCP and Settings polish

Status: review

## 1. Objective

Bring the Webhooks, Morning brief and UbyHost MCP settings pages onto the v2 card and key-value classes, add the standard Settings back header to each, and fix the verified P0/P1 issues on the core Settings sub-pages (Account, Data, Technical, Help).

## 2. Context

- Brief 2176 from the orchestrator (Batch 3).
- Existing v2 classes already defined in `static/app2.css`: `ui-section-card`, `card`, `airbnb-header`, `airbnb-back`, `airbnb-title`, `ui-kv`, `ui-kv-row`, `ui-kv-label`, `ui-kv-value`, `ui-field`, `ui-btn`, `ui-form-actions`.
- Webhooks: legacy `.ui-card` becomes `.ui-section-card`; `.ui-dl` becomes `.ui-kv` rows; inputs and labels wrapped in `.ui-field`; buttons grouped in `.ui-form-actions`; `.airbnb-header` with back arrow to `/settings/security`.
- Morning brief: same card and key-value conversion; back arrow to `/settings/account`; Save button in `.ui-form-actions`, separated from the preview card; `morning_brief.title` added to the English i18n block.
- MCP: same card conversion; back arrow to `/settings/security`; intro paragraph boxed in a card.
- Settings: Account shows the identity line only when it differs from the login email; the bilingual Morning brief label is now `settings.account.morning_brief` (cs, en, vi); amber callouts in the privacy and technical sections wrapped in `.ui-section`; codelist rows moved to `ui-kv` so "Purposes of stay" has clean spacing; the Registered address row renders only when the operator address is non-empty.

## 3. Files

- `go/internal/webhooks/templates/webhooks_settings.tmpl`
- `go/internal/briefing/templates/morning_brief.tmpl`
- `go/internal/briefing/i18n.json` (label key only)
- `go/internal/mcp/templates/mcp_settings.tmpl`
- `go/internal/web/settings/templates/settings.tmpl`
- `go/internal/web/settings/i18n.json` (label key only)
- `go/internal/web/settings/settings_test.go` (one assertion updated to new markup)
- `docs/tasks/2176-report.md`

## 4. Steps

1. Convert the three owner templates to v2 classes and add the back header.
2. Fix the Account, Data, Technical and Help issues in `settings.tmpl`.
3. Add the English morning-brief label key in the settings and briefing i18n files.
4. Update the one codelist assertion in `settings_test.go`.
5. Run the Go tests and context lint, then commit.

## 5. Do not touch

- `static/app2.css`, `static/list-filter-compact.css`, `shell.html`.
- Routing, handlers, Go logic, SQL, migrations.
- Other worktrees, and push or PR operations.

## 6. Commands

- `cd go && UBYHOST_TEST_DATABASE_URL="postgresql://postgres:postgres@127.0.0.1:5432/postgres" go test ./internal/webhooks/... ./internal/briefing/... ./internal/mcp/... ./internal/web/settings/... 2>&1 | tail -30`
- `python3 scripts/context_lint.py 2>&1 | tail -20`

## 7. Acceptance

- Each of the three owner sub-pages renders the airbnb header with a back arrow.
- No `.ui-card` or `.ui-dl` remains in the three owner templates.
- Account shows the email once; Help hides the Registered address row when empty.
- Go tests for the four packages pass; `context_lint.py` exits 0.
- Browser geometry and 390/768/1280 screenshots are not run in this pass and remain for the UX gate before merge.

## 8. Stop and ask

- If a Go test fails for a reason outside these templates, stop and report it rather than changing unrelated code.
- If a required class is missing from `static/app2.css`, report it; do not edit that file.

## 9. Report

See `docs/tasks/2176-report.md`.
