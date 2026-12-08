# 2136: Adaptive `Ultra` Shell Navigation & Unified Inbox UI (`go/internal/web/inbox/`)

Status: review
Depends on: 2135 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

1. Wire `billing.Capabilities` into `go/internal/hostweb/layout/` (`shelldata.go`, `layout.go`, `shell.html`) so `Standard`/`Max` navigation stays **100% identical** while `Ultra` (`HasPMS == true`) cleanly shows the `Ultra` desktop sidebar (`Today · Inbox (badge) · Calendar · Stays · Properties · Cleaning · Stay fees`) and Airbnb-minimal 5-slot phone tab bar (`Today · Inbox · Calendar · Stays · Menu`).
2. Build the **Unified Inbox** (`go/internal/web/inbox/`) at `GET /inbox`, `GET /inbox/{thread_id}`, `POST /inbox/{thread_id}/send`, `POST /inbox/{thread_id}/draft`, `POST /inbox/{thread_id}/teach` ("Save to Guide"), matching the approved `docs/design/mockup/ubyhost-ultra-inbox-v1.html` and `docs/design/design-system.md` (3-pane desktop 1280px, 2-pane + drawer 768–1024px, stacked cards + full-screen chat 390px, light mode only, works without JS).
3. Wire Channex `message` and `message_thread_booking_assigned` webhook events (including pre-booking Airbnb inquiries where `reservation_id IS NULL`) into `inbox_thread` / `inbox_message` and trigger async Leon draft generation.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` (all 10 rules + §5 checklist: one shell `host_page.html`, tokens only, no `<style>` or `style=""`, 12px min spacing, one primary coral CTA `[Send]`, clickable source chips `c12`, no fine print, CS/EN parity, zero em dashes, zero sideways scroll at 390/768/1280).
Security rules: cross-tenant `404` on foreign `thread_id`, non-Ultra `404`, CSRF on all POSTs, zero PII logged, outbound send verifies state machine `draft -> approved -> sending -> sent|failed` without double-sending.

Exact anchors (verify before editing):
- `go/internal/hostweb/layout/layout.go:776`: `SideNav                              []navLink`
- `go/internal/hostweb/layout/shell.html:294`: `<nav class="side-nav" aria-label="{{t "a11y.main_navigation"}}">`
- `go/internal/hostweb/layout/shell.html:335`: `<nav class="tabs" aria-label="{{t "a11y.main_navigation"}}">`
- `go/internal/hostweb/layout/shell.html:408`: `<nav class="ui-tabbar" aria-label="{{t "a11y.main_navigation"}}">`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/hostweb/layout/layout.go` | edit | Add `HasPMS bool` & `InboxBadge int` to shell view via `billing.ResolveCapabilities`; preserve existing `SideNav` byte-for-byte when `!HasPMS` (existing layout golden tests must stay 100% green!) |
| `go/internal/hostweb/layout/shell.html` | edit | Conditionally render `Ultra` sidebar Inbox item + phone tab bar (`Today · Inbox · Calendar · Stays · Menu`) ONLY when `.HasPMS` is true |
| `static/pms-inbox.css` | create | Token-only CSS for 3-pane desktop (`1280px+`), 2-pane tablet (`768-1023px`), and mobile (`390px`) Unified Inbox, Leon Draft card, clickable source chips, inline operational timeline pills, and Save-to-Guide bar (zero raw hex colors; light mode only) |
| `go/internal/web/inbox/store.go` | create | Tenant-scoped Postgres queries for `inbox_thread`, `inbox_message`, `needs_host` badge counts, `LinkThreadToBooking` (on `message_thread_booking_assigned`), and 5-step Czech compliance rail loader |
| `go/internal/web/inbox/handlers.go` | create | `GET /inbox` (filters: `needs_me|all|inquiries`), `GET /inbox/{id}`, `POST /inbox/{id}/send` (atomic state transition + Channex `SendBookingMessage`/`SendThreadMessage`), `POST /inbox/{id}/draft` (regenerate Leon draft), `POST /inbox/{id}/teach` (confirm 1-tap Save-to-Guide card creation/update) |
| `go/internal/web/inbox/i18n.json` | create | CS & EN strings (100% parity, zero em dashes) |
| `go/internal/web/inbox/templates/inbox.tmpl` | create | Light-mode Go template extending `host_page.html` with thread list, conversation stream, inline compliance pills, Leon Draft card + source chips, Save-to-Guide bar, and Stay/UbyPort compliance rail |
| `go/internal/web/inbox/inbox_test.go` | create | Thorough tests: cross-tenant `404` on GET & POST, non-Ultra `404`, CSRF check, Airbnb inquiry linking on `message_thread_booking_assigned`, safe outbound send (no double-send on duplicate submit), Save-to-Guide card creation, CS/EN parity, zero inline styles, zero em dashes |
| `go/cmd/ubyhost-web/register_web_inbox.go` | create | Mount `/inbox*` routes via `registerRoutes` |

## 4. Steps

1. Update `go/internal/hostweb/layout/layout.go` and `shell.html`:
   - Resolve `billing.ResolveCapabilities` using the loaded `billingRow` + email + `env.Getenv`.
   - When `!HasPMS`, render the EXACT existing markup so every existing golden test in `go/internal/hostweb/layout/` passes unchanged!
   - Add a dedicated unit test in `layout_test.go` verifying `HasPMS == true` renders `Inbox` in sidebar and phone tabbar, while `HasPMS == false` omits it completely.
2. Create `static/pms-inbox.css`, `go/internal/web/inbox/i18n.json`, and `templates/inbox.tmpl` strictly following `docs/design/design-system.md`.
3. Implement `go/internal/web/inbox/store.go`, `handlers.go`, and `go/cmd/ubyhost-web/register_web_inbox.go`.
   - Every handler checks login, `caps.HasInbox` (`404` if false), and `owner_user_id` (`404` cross-tenant).
   - `POST /inbox/{id}/send` transitions message `draft|approved -> sending` atomically before calling Channex outside any DB transaction, then marks `sent` or `failed`.
   - `POST /inbox/{id}/teach` writes the host-confirmed distilled card into `guide_item` (either for the thread's `apartment_id` or workspace default `apartment_id = NULL` when `scope=all`).
4. Write comprehensive tests in `go/internal/web/inbox/inbox_test.go`.
5. Run §6 commands (including existing layout golden tests!) and commit each step (`2136 step k`).

## 5. Do not touch

- Existing `go/internal/hostweb/layout/testdata/*.html` golden files (they test `!HasPMS` and MUST remain untouched and passing).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/hostweb/layout/... ./internal/web/inbox/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/hostweb/layout/... ./internal/web/inbox/... ./cmd/ubyhost-web/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] All existing `go/internal/hostweb/layout` golden tests pass with zero diff when `!HasPMS`.
- [ ] `Ultra` (`HasPMS`) renders `Inbox` with badge in desktop sidebar and `Today · Inbox · Calendar · Stays · Menu` on phone.
- [ ] Cross-tenant `404`, non-Ultra `404`, CSRF enforcement, Airbnb pre-booking inquiry linking, safe outbound send, and 1-tap Save-to-Guide all pass tests.
- [ ] Zero inline styles, zero raw hex in CSS, CS/EN parity, zero em dashes, `-race` clean.

## 8. Stop and ask

- Any existing layout golden test breaks for non-Ultra users.
- Any anchor in §2 not found verbatim.

## 9. Report

Write `docs/tasks/2136-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
