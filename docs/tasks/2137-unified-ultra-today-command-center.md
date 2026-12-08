# 2137: Unified `Ultra` Today Command Center (`go/internal/web/hostweb/`)

Status: review
Depends on: 2136 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Extend the host dashboard (`/` in `go/internal/web/hostweb/`) for `Ultra` (`billing.Capabilities.HasPMS == true`) into a calm, unified morning command center while keeping `Standard`/`Max` (`!HasPMS`) **byte-for-byte unchanged**:
1. **4-tile quiet summary strip (no money metrics):** `Needs reply` (coral if > 0), `Arriving today`, `Police due`, `Channel alerts` (green "All synced" or amber if open PMS exceptions exist).
2. **Unified "What needs you" action queue:** Merges open PMS items (unanswered guest threads, Leon `ask_host`/`upset` escalations, `pms_filed_stay_changed` / `pms_ari_failed` / `pms_contact_masked` exceptions) with existing Czech compliance items in strict urgency order, each with a direct 1-click action (`Review draft`, `Open stay`, `Remind guest`, `Check channels`).

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` (at most 4 summary tiles, no money metrics, one coherent attention area, coral signal only, light mode, works without JS, CS/EN parity, zero em dashes).

Exact anchors (verify before editing):
- `go/internal/web/hostweb/dashboard.go`: grep `func ` to locate main dashboard handler & `dashboardData`
- `go/internal/web/hostweb/dashboard_data.go`: grep `type ` to locate tile & needs-you builders
- `go/internal/web/hostweb/templates/dashboard.tmpl`: grep `needs-you|tile|summary` to locate the exact insertion points

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/hostweb/ultra_today.go` | create | `UltraTodayData`, `LoadUltraToday(ctx, pool, ownerID, now)` querying `inbox_thread` (`needs_host`), `agent_exception` (`pms_*`), and `pms_property_map` health; merges PMS action items into the prioritized "What needs you" slice cleanly |
| `go/internal/web/hostweb/dashboard.go` | edit | When `billing.ResolveCapabilities(...).HasPMS`, attach `UltraToday` data; when `!HasPMS`, skip all PMS queries and leave existing behavior untouched |
| `go/internal/web/hostweb/templates/dashboard.tmpl` | edit | Render the 4-tile Ultra summary strip and unified PMS + compliance action rows ONLY when `.HasPMS` is true |
| `go/internal/web/hostweb/i18n.json` | edit | Add CS & EN keys for Ultra Today tiles & PMS action labels (zero em dashes) |
| `go/internal/web/hostweb/ultra_today_test.go` | create | Unit tests verifying: `!HasPMS` renders existing dashboard untouched (all existing `dashboard_test.go` golden tests stay green), `HasPMS` shows max 4 tiles with zero money metrics, priority ordering puts `upset`/overdue before routine items, cross-tenant isolation (`owner_user_id` strictly scoped) |

## 4. Steps

1. Inspect `dashboard.go`, `dashboard_data.go`, and `templates/dashboard.tmpl` around the anchors.
2. Create `go/internal/web/hostweb/ultra_today.go` with clean, parallel-safe Postgres queries scoped strictly to `owner_user_id = $1`.
3. Wire `UltraToday` into `dashboard.go` and `dashboard.tmpl` strictly gated by `.HasPMS`.
4. Add CS & EN keys to `go/internal/web/hostweb/i18n.json`.
5. Write `go/internal/web/hostweb/ultra_today_test.go` and verify ALL existing `go/internal/web/hostweb` tests stay green with `-race`.
6. Run §6 commands and commit each step (`2137 step k`).

## 5. Do not touch

- `go/internal/web/hostweb/testdata/dashboard_golden.json` (must remain green for `!HasPMS`).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/web/hostweb/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/web/hostweb/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] All existing `go/internal/web/hostweb` tests (including `dashboard_golden.json`) pass unchanged for `Standard`/`Max`.
- [ ] `Ultra` Today displays exactly 4 summary tiles (zero money metrics) and one unified PMS + compliance "What needs you" queue.
- [ ] Cross-tenant scoping verified; CS/EN parity; zero em dashes; `-race` clean.

## 8. Stop and ask

- Any existing dashboard golden test fails for `!HasPMS`.
- Any anchor not found verbatim.

## 9. Report

Write `docs/tasks/2137-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
