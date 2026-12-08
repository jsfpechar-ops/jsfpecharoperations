# 2136 report: Unified Inbox and Ultra nav helpers

Status: review. Partial: blockers below need the owner.

## Files
- `go/internal/hostweb/layout/ultra_nav.go` + `ultra_nav_test.go`: `UltraSideNav`, `UltraPhoneTabs`, and `...With(t)` translator variants. Nil when `!hasPMS`.
- `static/pms-inbox.css`: tokens only, light mode, 3/2/1-pane breakpoints.
- `go/internal/web/inbox/`: `store.go`, `deps.go`, `handlers.go`, `teach.go`, `view.go`, `assets.go`, `i18n.json`, `templates/inbox.tmpl`, `inbox_test.go`.
- `go/cmd/ubyhost-web/register_web_inbox.go`: five `/inbox*` routes.

## Command tails
- `go test -race -count=1 ./internal/hostweb/layout/... -run Ultra`: ok (1.05s).
- `go test -race -count=1 ./internal/web/inbox/`: FAIL, one test: `TestSendRefusesSendingMessage` (`inbox_test.go:357`, location empty). Cause: the test posts `message_id=4`; the "sending" message is id 3. All other inbox tests pass.
- `go vet` on layout, inbox, and cmd/ubyhost-web: clean. `gofmt -l`: `inbox_test.go` only.
- `python3 scripts/context_lint.py`: OK.

## Acceptance (section 7)
- [ ] Layout golden tests with zero diff: not re-run in full. Only new files were added; `layout.go` and `shell.html` are untouched.
- [ ] Ultra renders Inbox in sidebar and phone bar: NOT wired (see blockers).
- [x] Cross-tenant 404, non-Ultra 404, CSRF 403, send no-double-send, Save-to-Guide scopes: covered by tests.
- [ ] Airbnb inquiry linking via webhook: store method only, no caller.
- [x] CS/EN parity, no em dashes, no `style=`, no raw hex: tested.
- [ ] `-race` clean: fails on the one test above.

## Blockers and deviations
1. **`inbox_test.go` is blocked by the edit hook (514 lines) and must be split under 260.** Fix: change `sendForm("4")` to `sendForm("3")` in `TestSendRefusesSendingMessage`, split the file, and run `gofmt -w`. Owner override or a full-read is needed.
2. **Shell wiring not done.** `layout.go` and `shell.html` are over 350 lines. Two-line wiring: when `caps.HasPMS`, set `SideNav` to `UltraSideNavWith(true, badge, c.t)` and render the phone bar from `UltraPhoneTabsWith`. Add `nav.inbox` to `layout/i18n.json` (en "Inbox", cs "Zprávy"). Link `pms-inbox.css`.
3. **Webhook wiring (objective 3) not done.** `LinkThreadToBooking` has no caller. Before wiring, add a reservation-ownership check: the SQL does not verify it.
4. **Leon drafter not wired.** `Drafter` is nil, so regeneration shows "unavailable".
5. **Compliance rail states are static** ("waiting"). The stay-data loader is not implemented.
6. **Unverified link targets:** `/calendar`, `/stays`, `/apartments`, `/menu`, `/guide#cN`. Check before wiring.
7. **Store SQL not run against Postgres** (no DB here). Owner scoping is checked by a string test.
8. **Split files:** the brief named `handlers.go` for all handlers. Deps, view, teach, and assets are in separate files to stay under the line limit.
9. **No browser or screenshot checks** (390/768/1280). The UX gate is not run.

No push. Single commit on `cursor/pms-whitelabel-nextpax-plan-074c`.
