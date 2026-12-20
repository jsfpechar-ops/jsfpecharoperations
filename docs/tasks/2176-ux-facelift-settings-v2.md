# Brief 2176: Settings v2 parity for Webhooks, Morning brief, MCP and Settings polish

Status: review

## 1. Objective

Bring the Webhooks, Morning brief and UbyHost MCP settings pages onto the v2 card and key-value classes, add the standard Settings back header to each, and fix the verified P0/P1 issues on the core Settings sub-pages (Account, Data, Technical, Help).

## 2. Scope

In scope:
- `go/internal/webhooks/templates/webhooks_settings.tmpl`
- `go/internal/briefing/templates/morning_brief.tmpl`
- `go/internal/mcp/templates/mcp_settings.tmpl`
- `go/internal/web/settings/templates/settings.tmpl`
- `go/internal/web/settings/i18n.json`, `go/internal/briefing/i18n.json` (labels only)
- `go/internal/web/settings/settings_test.go` (one assertion updated to new markup)

Out of scope: `static/app2.css`, `static/list-filter-compact.css`, `shell.html`, routing, handlers, and any Go logic.

## 3. Inputs

- Brief 2176 from the orchestrator (Batch 3).
- Existing v2 classes already defined in `static/app2.css`: `ui-section-card`, `card`, `airbnb-header`, `airbnb-back`, `airbnb-title`, `ui-kv`, `ui-kv-row`, `ui-kv-label`, `ui-kv-value`, `ui-field`, `ui-btn`, `ui-form-actions`.

## 4. Changes

- Webhooks: legacy `.ui-card` becomes `.ui-section-card`; `.ui-dl` becomes `.ui-kv` rows; inputs and labels wrapped in `.ui-field`; buttons grouped in `.ui-form-actions`; added `.airbnb-header` with back arrow to `/settings/security`.
- Morning brief: same card and key-value conversion; back arrow to `/settings/account`; the Save button now sits in `.ui-form-actions`, separated from the preview card; added `morning_brief.title` to the English i18n block.
- MCP: same card conversion; back arrow to `/settings/security`; intro paragraph boxed in a card so prose is no longer unboxed.
- Settings: Account shows the identity line only when it differs from the login email (no double email); the bilingual Morning brief label is now a translated key `settings.account.morning_brief` (cs, en, vi); amber callouts in the privacy and technical sections wrapped in `.ui-section` for spacing; codelist rows moved to `ui-kv` so "Purposes of stay" has clean label/value spacing; the Registered address row renders only when the operator address is non-empty.

## 5. Constraints

- No edits to `static/app2.css`, `static/list-filter-compact.css`, or `shell.html`.
- Light mode only, no new dependency, no new outbound request, no change to personal-data fields.
- No SQL or migration changes.

## 6. Tests

- `UBYHOST_TEST_DATABASE_URL=... go test ./internal/webhooks/... ./internal/briefing/... ./internal/mcp/... ./internal/web/settings/...` passes.
- `python3 scripts/context_lint.py` exits 0.
- One settings assertion (codelist rows) updated to the `ui-kv-label` / `ui-kv-value` markup.

## 7. Acceptance

- Each of the three owner sub-pages renders the airbnb header with a back arrow.
- No `.ui-card` or `.ui-dl` remains in the three owner templates.
- Account shows the email once; Help hides the Registered address row when empty.
- Browser and 390/768/1280 screenshot checks are not run in this executor pass and remain for the UX gate before merge.

## 8. Risks

- The `ui-section` wrappers add vertical spacing only through the existing `.ui-section` rule; if that rule has no margin, the callout spacing is minimal. The UX gate must confirm visually.
- `icon` and `t` helpers are used in the three owner templates; the package tests render them successfully.

## 9. Report

See `docs/tasks/2176-report.md`.
