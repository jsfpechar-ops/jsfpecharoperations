# 2162 report: Airbnb / Mews inbox visual overhaul and clean empty state

Status: review

## Files changed (uncommitted)
- `go/internal/web/inbox/templates/inbox_empty.tmpl` (new): `inbox.empty` template with the heading, subtitle, `Connect channels` primary CTA to `/channels`, `Inbox settings` secondary CTA, and `Show all` link when a filter is active.
- `go/internal/web/inbox/templates/inbox.tmpl`: grid wrapped in `{{if or .Threads .Active}}`; `{{else}}` calls `{{template "inbox.empty" .}}`; `.inbox-rail` renders only with an active thread; `.inbox--idle` class when no thread is active; avatar added to `.inbox-thread-head`; asset version bumped to `20261209-2`.
- `go/internal/web/inbox/view.go`: `Initials` field on `threadView`, set via existing `guestInitials`.
- `go/internal/web/inbox/i18n.json`: new `inbox.empty.{title,body,connect,settings,show_all}` keys in CS and EN; `inbox.thread.empty` copy now `Vyberte konverzaci vlevo` / `Select a conversation`.
- `go/internal/web/inbox/inbox_test.go`: `templates/inbox_empty.tmpl` added to the per-file loop in `TestTemplateAndCSSRules`. Coverage only, no assertion loosened.
- `static/pms-inbox.css`: 1440px cap on `[data-inbox-root], .inbox`; empty card and `.inbox--idle` (2-column 320px | 1fr at 1024px+); 4rem sticky thread head; `.inbox-msgs` canvas background; guest, host, and Leon bubble styles; desktop columns 320px | 1fr | 300px.

No changes to `static/pms-inbox.js`, `layout/*`, `pmsweb/*`, or `pmscal/*`. `TestDesignSystemInvariants` was not changed.

## Test output
```
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/inbox	4.355s
```
`go test -v` shows 23 `--- PASS`, 0 `--- SKIP`. `gofmt -l` reported nothing.

## Not run
- `test_ultra_pages_layout_lint_browser.py` and the 390/768/1280 screenshots. The brief's acceptance criteria require them; they are not in the brief §6 command. Run or confirm them before merge (AGENTS rule 10 UX gate).
- Composer keeps square bottom corners on desktop (`border-radius: 0`). The brief's "rounded bottom" was not applied because the outer frame already clips it.

## Owner steps left
- Merge only after the UX gate above is done. Nothing committed or pushed.
