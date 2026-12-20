# 2171 report: Eye toggle to reveal saved permanent entry codes

Status: review
Branch: cursor/entry-code-eye-reveal-16af (not pushed, no PR)

## Changed files

- go/internal/apartmententrycode/store.go: `LoadPlain`
- go/internal/web/ai/guide_access.go: `reveal` case (encoding/json import)
- go/internal/web/ai/guide_access_test.go: `TestAccessRevealRequiresOwnerAndCSRF`
- go/internal/web/properties/apartmentdetail/apartment_detail.tmpl, go/internal/web/ai/guide/templates/access.tmpl: eye button
- go/internal/web/properties/apartmentdetail/i18n.json, i18n_keys.txt; go/internal/web/ai/guide/i18n.json
- static/app.js, static/list-filter-compact.css
- go/internal/hostweb/layout/shell.html, testdata/*.html: version bump
- docs/tasks/2171-entry-code-eye-reveal.md, docs/tasks/2171-report.md

## Tests

Command: `UBYHOST_TEST_DATABASE_URL=... go test ./internal/apartmententrycode/... ./internal/web/ai/... ./internal/web/properties/... ./internal/hostweb/layout/...`

```
ok  	.../internal/apartmententrycode	1.589s
ok  	.../internal/web/ai	66.106s
ok  	.../internal/web/properties	35.299s
ok  	.../internal/hostweb/layout	2.007s
```

`TestAccessRevealRequiresOwnerAndCSRF` ran and passed with `-v`.

`python3 scripts/context_lint.py`: `context lint: OK` (WARN lines are pre-existing open-brief overlaps).

## Issues and gaps

- Not run: browser and geometry tests (`test_layout_lint_browser.py`) and 390/768/1280 screenshots. The brief did not ask for them, but AGENTS.md rule 7 and 10 require them for template and CSS changes. The owner's UX gate is still open for this PR.
- The vi section of `go/internal/web/ai/guide/i18n.json` has no `access_page.*` keys, so no vi entries were added there.
- `go/internal/web/booking/templates/shell.tmpl` still loads the old `app.js` and CSS versions. The brief did not name it, so it was left alone. The eye button is not on booking pages.
- Not pushed and no PR was opened, per instructions.
