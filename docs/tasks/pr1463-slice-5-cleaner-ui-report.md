# PR #1463 Slice 5 report: cleaner turnover, receipts, nav gating (F06, F11, F14, F16)

Status: review for Slice 5B1 (F16). Slice 5A (F06, F11) is done. F14 is still open and is the next turn (5B2), approved by the orchestrator for `go/internal/web/inbox/store.go`, `go/internal/web/ai/leon_inbox.go`, migration `00048`, and the schema golden. PR #1463 stays draft.

## Slice 5A (done, commit `662c411a2`)

- F06, `go/internal/web/cleaning/turnover.go` `SetTurnover`: transaction opens first; parent `cleaning_event` row locked `FOR UPDATE` and rechecked for `state='scheduled'`, apartment scope, and the edit window in the same tx.
- F11, `go/internal/web/cleaning/shared_turnover.go` `turnoverEditWindow`: Prague today through today+7, used by the card GET and the tap POST. Schedule route still registered at `cmd/ubyhost-web/register_web_cleaning.go:23`.
- Tests: `go test ./internal/web/cleaning/... ./cmd/ubyhost-web/...` ok; `gofmt -l .` and `go vet` clean; `migration_guard.py origin/main` OK. New PG tests skip here (no `UBYHOST_TEST_DATABASE_URL`, no local Postgres), so they still need a CI or PG run.
- Confirmed by owner: shared window is intended; serialized no-lost-update is sufficient (no hidden revision 409).

## Slice 5B, F14: blocked (no code changed)

Finding: the stored evidence the brief needs does not exist yet.

- `inbox_message` has no `actor` or dispatch-outcome column. Its schema (`migrations_pg/00034_inbox_and_guide_defaults.sql`) has only `sender`, `state`, `sent_at`, and `leon_*` fields. `approved_by_user_id` lives on another table (`00038_havel_action_approval.sql`).
- `receipt_24h_pg.go` (`ultraReceiptSQL`) still checks `leon_autonomy_policy` / `workspace_leon_settings.auto_reply_level` at read time.
- `shadow_graduation.go:30` (`CountLeonApprovedDrafts`) counts `sender='leon' AND state IN ('approved','sending','sent')`, so automatic sends count as approvals.
- `admin_health.go:190` counts Leon `sent` rows by `created_at` and `agent_exception` and `leon_correction_log` rows. It has no `channel_mapping` transition evidence for OAuth incidents.
- Writing actor and outcome at dispatch means editing `go/internal/web/inbox/store.go` (`sqlTransition`, `sent_at` write) and the dispatch call site in `go/internal/web/ai/leon_inbox.go`. Both are outside this slice's file list, so the brief's stop rule applies.
- Dependency: Slice 2 (or an explicit owner approval to widen this slice) must add an additive audit table, for example `leon_send_audit (owner_user_id, thread_id, message_id, actor, outcome, dispatched_at)` in `migrations_pg/00048_leon_send_audit.sql`. The next free number is 00048 (00047 is the last file; 00048 was removed in `9659a8c23`). It must also write the row at dispatch. Only then can F14 counters read recorded evidence.
- Not done on purpose: a read-side table with no writers would show zero Leon replies. That is worse than the current proxy.

## Slice 5B1, F16: implemented (commit on top of `88348f223`)

What changed: `hostweb/layout/ultra_nav.go` (`delegatedNavHidden` reads `hostweb.DelegatedRouteAllowed`; `*For` builders take a hidden map; More tab kept for logout), `layout/layout.go` (`shell.NavHidden` set only for `Delegated && !Impersonating`, passed to the view), `layout/shell.html` (sidebar, tab bar, More sheet, account menu, and autopilot pill wrapped in `index .NavHidden` checks), `layout/ultra_nav_test.go` (manager and reception hidden sets, owner full nav, delegated visible links).

Facts verified:
- Delegated gate: `go/internal/hostweb/gate.go` `DelegatedRouteAllowed` (lines 103 to 125). `/`, `/channels`, `/apartments`, `/stay-fees`, `/invoices`, `/reservations`, `/cleaning`, `/settings`, `/team`, `/guide`, and `/inbox/settings` are denied for delegated sessions. `/inbox` and `/reviews` need `inbox.write`. `/calendar` needs `calendar.read`. `/statements` needs `statements.read`. `/inbox/settings` needs `pricing.write`. `/menu` is allowed.
- Roles (`go/internal/team/rbac.go`): owner, manager (pricing, inbox, stays, cleaning, statements, calendar), reception (inbox, stays, calendar), cleaner, read_only.
- `go/internal/hostweb/layout` already imports `hostweb` (`layout.go:59`), so the layout can call `hostweb.DelegatedRouteAllowed` without a cycle.
- Live shell is `go/internal/hostweb/layout/shell.html`, not the builders. `UltraSideNav*` and `UltraPhoneTabs*` in `ultra_nav.go` are called only from tests.
- Ultra blocks in `shell.html`: `layout.shell_ultra` (line 426; sidebar nav 431 to 446, autopilot pill 448, account menu 466 to 474), `layout.shell_ultra_tabbar` (line 498; tab bar 500 to 505, More sheet 510 to 523).
- View model: `layout.go` struct fields near 894 to 900; `v.LeonAutopilot = sh.LeonAutopilot` near 1021.

Planned change (for the next session):
1. `ultra_nav.go`: add `delegatedNavHidden(role) map[string]bool` that calls `hostweb.DelegatedRouteAllowed(GET, href, role)` over the Ultra hrefs. Add `*For` builders that take the hidden map. Keep the More tab (its sheet holds logout).
2. `layout.go`: add `NavHidden map[string]bool`; set it only when `sh.Delegated && !sh.Impersonating`, using `sh.RoleOrOwner()`.
3. `shell.html`: wrap each Ultra sidebar, tab bar, account-menu, and More-sheet link in `{{if not (index .NavHidden "/x")}}`. Gate the autopilot pill on `/inbox/settings`, and `/team` on `and .CanTeam`.
4. `ultra_nav_test.go`: owner sees the full nav; manager hidden set is `/`, `/apartments`, `/channels`, `/cleaning`, `/guide`, `/invoices`, `/reservations`, `/settings`, `/stay-fees`, `/team`; reception adds `/inbox/settings` and `/statements`.
5. Residual risk: the More tab keeps an `href="/settings"` no-JS fallback that returns 403 for delegates. Decide whether to change it.

## Commands

- `gofmt -l .`: empty.
- `go vet ./internal/hostweb/...`: empty.
- `go test ./internal/hostweb/... ./cmd/ubyhost-web/... -count=1`: `ok` for `hostweb`, `hostweb/layout`, and `cmd/ubyhost-web`.
- `python3 scripts/context_lint.py`: `context lint: OK` (warnings only, pre-existing).
- Not run: browser layout gate and 390/768/1280 screenshots (deferred to the final verification pass, per the orchestrator). The shell template is not rendered by a dedicated test, so the `index .NavHidden` branches are verified only by parse and build. Render check belongs to that pass.
- Browser layout gate and screenshots: deferred to the final verification pass after 5B is complete.

## Deviations and open questions

- Owner decision needed: allow `leon_inbox.go` and `inbox/store.go` in this slice (plus migration 00048), or take F14 as Slice 2 and close 5B with F16 only.
- F16 is not started in code. Next session should begin at "Planned change" above.

## Owner steps left

- Run the PG-backed cleaning tests in CI (or with `UBYHOST_TEST_DATABASE_URL`) before merge.
