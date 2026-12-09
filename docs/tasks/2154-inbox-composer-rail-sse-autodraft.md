# 2154: Migration 00040 + Enterprise Inbox Composer, Live Compliance Rail, InboxBadge, SSE & Auto-Draft (Phase M1a)

Status: done
Depends on: 2153 | Base commit: 0dd1ce1bf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Upgrade UbyHost Ultra's Unified Inbox with migration `00040_pms_inbox_m1.sql`, live unread `InboxBadge` in `layout.loadShell`, full live `<stay_context>` + real 5-step Czech Compliance Rail + 1-click `[Copy guest link]`, unified free-text host composer + inline Leon draft editing, real-time tenant-scoped SSE (`/inbox/events`), and async Leon auto-drafting with Level 2 opt-in safe autopilot (2nd-model verification). Also fix `hostweb.Login` to load `WorkspaceBilling` on GET requests when `UBYHOST_PMS_ENABLED=1` so all Ultra routes resolve capabilities accurately.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` + `static/tokens.css`.
All outbound OTA sends enforce `doNoRetry`, provider message ID persistence, detached outcome context (`context.WithoutCancel`), per-thread advisory lock serialization (`inbox_send`), and unresolved-send lock (`sending` / `unknown_outcome`).

## 3. Files

| Path | Action | What |
|---|---|---|
| `migrations_pg/00040_pms_inbox_m1.sql` | create | Per-property OTA journey toggles, `pms_journey_message` (`UNIQUE(reservation_id, kind)`), and M1 hot-path indexes. |
| `go/internal/statemachine/tables.go` | edit | Add `pms_journey_message.state` transitions. |
| `go/internal/statemachine/tables_test.go` | edit | Update machine count and test `pms_journey_message.state`. |
| `go/internal/hostweb/gate.go` | edit | Load `WorkspaceBilling` on GET/POST whenever `billing.PMSEnabled` is true. |
| `go/internal/hostweb/layout/layout.go` | edit | Query live unread `inbox_thread` (`needs_host = true`) count in `loadShell` and populate `InboxBadge`. |
| `go/internal/hostweb/layout/shell.html` | edit | Add Ultra V2 mobile tabbar slot + `data-inbox-badge` / `data-inbox-nav` hooks. |
| `go/internal/hostweb/layout/layout_inbox_badge_test.go` | create | Real Postgres 17 integration test for live `InboxBadge`. |
| `go/internal/web/inbox/stay_context.go` | create | Live non-PII Postgres stay & 5-step Czech compliance loader (`LoadStayDetails`). |
| `go/internal/web/inbox/broker.go` | create | Tenant-scoped SSE `Broker` + `GET /inbox/events` handler. |
| `go/internal/web/inbox/autodraft.go` | create | Async `AutoDrafter` (workspace rate cap, unresolved-send lock, Level 2 safe autopilot + `SecondModelVerifier`). |
| `go/internal/web/inbox/drafter_gw.go` | edit | Populate live `<stay_context>` via `LoadStayDetails` and expose `DraftWithMeta`. |
| `go/internal/web/inbox/ingest.go` | edit | Return newly inserted guest message count via `UpsertFromProviderWithCount`. |
| `go/internal/web/inbox/store.go` | edit | Atomic `ClaimDraftForSend`, `InsertHostReplySending`, `HasUnresolvedSend`, `InsertEscalation`, `ClearNeedsHost`, `CountUnread`, and settings store methods. |
| `go/internal/web/inbox/deps.go` | edit | Wire `Broker`, `StayLoader`, and settings render support. |
| `go/internal/web/inbox/handlers.go` | edit | Inline Leon draft editing (`POST /inbox/{id}/send`), free-text reply (`POST /inbox/{id}/reply`), live rail, SSE publish. |
| `go/internal/web/inbox/view.go` | edit | Live 5-step compliance rail (`railStepsForStay`), stay summary, escalation banner, and clean draft separation. |
| `go/internal/web/inbox/templates/inbox.tmpl` | edit | Unified Mews-calm composer, source chips, live Stay check rail + `[Copy guest link]`. |
| `go/internal/web/inbox/i18n.json` | edit | CS/EN parity strings (zero em dashes). |
| `static/pms-inbox.css` | edit | Token-only responsive styles for 390/768/1280px. |
| `static/pms-inbox.js` | create | Progressive-enhancement SSE badge/thread updater + `Ctrl/Cmd+Enter` submit. |
| `go/internal/web/inbox/inbox_test.go` | edit | Update draft-send fixture setup and enforce template rules on `inbox_settings.tmpl`. |
| `go/internal/web/inbox/m1_pg_test.go` | create | Real Postgres 17 integration tests covering every M1 SQL path. |

## 4. Steps

1. Add `migrations_pg/00040_pms_inbox_m1.sql` and register `pms_journey_message.state`.
2. Wire live `InboxBadge` in `layout` and `WorkspaceBilling` loading in `hostweb/gate.go`.
3. Implement `stay_context.go`, `broker.go`, `autodraft.go`, and unified composer/draft editing in `go/internal/web/inbox/`.
4. Prove all SQL paths against real Postgres 17 under `-race` and pass Chromium `tests/layout_lint.js`.

## 5. Do not touch

- Existing `go/internal/hostweb/layout/testdata/*.html` golden files.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/hostweb/... ./internal/web/inbox/... ./internal/statemachine/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance

- [x] Real Postgres 17 integration tests pass under `-race` for live `<stay_context>`, 5-step compliance rail, `InboxBadge`, inline draft edit, custom reply, unresolved-send lock, detached outcome persistence, SSE tenant isolation, and Level 1/2 auto-drafting.
- [x] Zero layout-lint findings across `390 / 768 / 1280 px` in real Chromium; all screenshots inspected.

## 8. Stop and ask

- Any existing layout golden test breaks for non-Ultra users.

## 9. Report

Written in `docs/tasks/2154-report.md`.
