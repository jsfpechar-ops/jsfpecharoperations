# 2171: Eye toggle to reveal saved permanent entry codes

Status: review
Depends on: none | Base commit: 44386df16 | Branch: cursor/entry-code-eye-reveal-16af
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Host owners can show a saved entry code on the access page with an eye toggle, instead of only seeing `••••5`. The code is decrypted only on an owner-only, CSRF-protected POST, and never appears in the page HTML.

## 2. Context

- Pages stay masked on GET. Plaintext leaves the server only in the `action=reveal` POST response (`Cache-Control: no-store`).
- Never log the code.
- Light mode only. The toggle is a real `<button>` with `aria-pressed` and `aria-label`, and works without JS as a button that does nothing (the reveal needs JS).
- Owner-only: a stranger or an empty slot gets 404.

## 3. Files

| Path | Action | What |
|---|---|---|
| go/internal/apartmententrycode/store.go | edit | `LoadPlain` decrypts one code by position |
| go/internal/web/ai/guide_access.go | edit | `reveal` case in `accessPost` |
| go/internal/web/ai/guide_access_test.go | edit | `TestAccessRevealRequiresOwnerAndCSRF` |
| go/internal/web/properties/apartmentdetail/apartment_detail.tmpl | edit | eye button beside `{{.Masked}}` |
| go/internal/web/ai/guide/templates/access.tmpl | edit | eye button beside `{{.Masked}}` |
| go/internal/web/properties/apartmentdetail/i18n.json, i18n_keys.txt | edit | `property_page.entry_codes.show` / `.hide` |
| go/internal/web/ai/guide/i18n.json | edit | `access_page.show_code` / `.hide_code` (cs, en; vi section has no access_page keys) |
| static/app.js | edit | delegated click handler for `[data-entry-code-reveal]` |
| static/list-filter-compact.css | edit | `.entry-code-value-wrap`, `.entry-code-reveal` styles |
| go/internal/hostweb/layout/shell.html, testdata/*.html | edit | bump `app.js?v=` and `list-filter-compact.css?v=` to `20261219-entry-reveal1` |
| docs/tasks/2171-entry-code-eye-reveal.md, 2171-report.md | add | this brief and its report |

No other file may change.

## 4. Steps

1. Add `LoadPlain` to the store.
2. Add the `reveal` case to `accessPost`: validate position 1..3, load keys, decrypt, return JSON with no-store.
3. Add the test covering owner, stranger, empty slot, no-CSRF, and page masking.
4. Add i18n keys to both JSON files and key lists.
5. Add the eye button to both templates.
6. Append JS handler and CSS.
7. Bump asset versions in shell and testdata.
8. Run the Go tests and `scripts/context_lint.py`.
9. Write the report, set `Status: review`, commit.

## 5. Do not touch

Anything outside the files in section 3. Do not push, do not open a PR, do not merge. Hard rules from AGENTS.md: no new dependency, no new outbound request, no logging of codes, SQL only through the store helpers.

## 6. Commands

```bash
cd go && go test ./internal/apartmententrycode/... ./internal/web/ai/... ./internal/web/properties/... ./internal/hostweb/layout/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance

- [x] `GET` HTML stays masked (`••••4`); `TestAccessSaveTypesAndSecrecy` passes.
- [x] Owner `POST action=reveal` returns `200 application/json` with `Cache-Control: no-store`; strangers/missing slots get `404`.
- [x] Eye toggle reveals and hides the code at 390 px and 1280 px.
- [x] `go test` and `python3 scripts/context_lint.py` pass.

## 8. Stop and ask

Stop if an excerpt is missing, a test fails twice, or a file outside §3 needs a change.

## 9. Report

See `docs/tasks/2171-report.md`.
