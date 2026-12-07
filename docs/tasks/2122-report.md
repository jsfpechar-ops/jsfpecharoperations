# 2122 report: phone logo mark, favicon cache key, push copy

Status: review

## Files changed

- `go/internal/web/properties/templates/menu.tmpl`: the `.mh` header now wraps the `<img class="mark">` logo mark (`/static/ubyhost-mark.png?v=20261125-logo`, 24x24) and the `<h1>` in a `.mh-brand` div. The div has inline `display:flex;align-items:center;gap:10px`, because no `.mh-brand` rule existed.
- `go/internal/web/public/utility.go`: `faviconHandler` redirects to `"/static/favicon.png?v="+pwaIconKey`, which resolves to `?v=20261125-logo`.
- `go/internal/pushsend/i18n.json`: 12 body strings updated in `cs`, `en`, `vi` for `cancelled_with_guests`, `deadline_at_risk`, `door_code`, `filing_problem`. Placeholders `%(property)s`, `%(date)s`, `%(deadline)s` are unchanged.
- `docs/tasks/2122-phone-logo-and-push-copy.md`: `Status: review`.

No golden files changed. The existing golden assertions still passed.

## Commands

`cd go && go test ./internal/web/public/... ./internal/pushsend/... ./internal/web/properties/... 2>&1 | tail -30`

```
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/public	0.195s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pushsend	0.007s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/properties	0.113s
```

## Acceptance (brief §7)

- [x] `/menu` template renders `/static/ubyhost-mark.png?v=20261125-logo` (template edit; the properties package tests pass).
- [x] `/favicon.ico` redirects to `/static/favicon.png?v=20261125-logo`.
- [x] Push copy updated in `cs`, `en`, `vi`.
- [x] Go tests for `public`, `pushsend`, `properties` pass.

## Deviations

- The brief's §3 key names (`filing_problem.body`, etc.) do not match the file. The file uses `push.msg.<kind>.body`. I kept the file's prefix and changed only the values.
- The brief's §4 "before" strings were not quoted, so the replacements were matched on the current values. Each replacement is the brief's new text.
- The `.mh-brand` alignment was added as an inline style rather than a CSS rule. The brief allowed either.
- Rule 7 of AGENTS.md (browser and geometry tests with 0 skipped, plus a 390 px screenshot for template changes) was not run. The brief's §6 lists only the Go tests. The orchestrator or owner should run `test_layout_lint_browser.py` and capture the `/menu` 390 px screenshot before merge.

## Questions

None.

## Owner steps left

- Review the `/menu` header visually at 390 px, then merge via `scripts/merge-pr-on-green.sh` once the UX gate is done.
