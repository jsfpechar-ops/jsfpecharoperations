# 2155: Leon Inbox Settings UI, Workspace-Default Guide Editor & Automated OTA Guest Check-In Journey (Phase M1b)

Status: done
Depends on: 2154 | Base commit: 0dd1ce1bf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Expose `workspace_leon_settings`, per-property automated OTA check-in journey toggles, and a Workspace-Default Guide card editor (`apartment_id IS NULL`) at `/inbox/settings`, and ship the idempotent automated OTA Guest Check-In Journey (`go/internal/pms/journey.go`) sending localized welcome + optional T-24h reminder messages containing the guest's permanent UbyHost check-in link.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` §5b (Wolt narrow `ui-page-narrow` + `ui-section-card`, inline `?` help beside heading, zero nested boxes, tokens only).
Safety rules: `UNIQUE(reservation_id, kind)` in `pms_journey_message`, `doNoRetry` on `SendBookingMessageWithID`, detached outcome persistence, zero duplicate sends.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/inbox/settings.go` | create | Handlers for `GET /inbox/settings`, `POST /inbox/settings/leon`, `POST /inbox/settings/journey`, `POST /inbox/settings/guide`, `POST /inbox/settings/guide/{id}/delete`. |
| `go/internal/web/inbox/templates/inbox_settings.tmpl` | create | Wolt-calm settings UI for Leon tone/mode, OTA journey toggles, and workspace-default Guide cards. |
| `go/internal/pms/channex/messaging.go` | edit | Add `SendBookingMessageWithID` (`doNoRetry`, returns Channex message ID). |
| `go/internal/pms/journey.go` | create | `JourneyRunner.ProcessPendingJourneys`: localized (`cs`/`en`) welcome + T-24h reminder delivery with at-most-once Postgres claim. |
| `go/internal/pms/journey_pg_test.go` | create | Real Postgres 17 integration test proving property gating, localization, permanent check-in URL, T-24h incomplete filter, zero duplicates, and `unknown_outcome` non-retry. |
| `go/cmd/ubyhost-web/register_web_inbox.go` | edit | Mount `/inbox/events`, `/inbox/settings*`, and `/inbox/{id}/reply` with shared SSE broker. |
| `go/cmd/ubyhost-web/register_pms.go` | edit | Wire `AutoDrafter`, `sharedInboxBroker`, and `JourneyRunner` into `pmsWorkerTask` and `syncPMSMessages`. |
| `tests/test_ultra_inbox_browser.py` | create | Permanent Chromium `tests/layout_lint.js` UX gate for `/inbox`, `/inbox/{id}`, and `/inbox/settings` at `390 / 768 / 1280 px`. |

## 4. Steps

1. Implement `/inbox/settings*` handlers and `inbox_settings.tmpl`.
2. Add `SendBookingMessageWithID` and `JourneyRunner` in `go/internal/pms/`.
3. Wire routes, SSE broker, `AutoDrafter`, and `JourneyRunner` in `go/cmd/ubyhost-web/`.
4. Run real Postgres 17 integration tests and Chromium UX gate.

## 5. Do not touch

- Do not enable `UBYHOST_PMS_ENABLED` or `UBYHOST_ULTRA_PUBLIC` by default.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/pms/... ./internal/web/inbox/... ./cmd/ubyhost-web/... 2>&1 | tail -30
UBYHOST_REQUIRE_BROWSER=1 UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" pytest -v tests/test_ultra_inbox_browser.py 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance

- [x] Leon settings, workspace-default Guide CRUD, and per-property OTA journey toggles work with cross-tenant isolation and CSRF protection.
- [x] Automated OTA welcome & T-24h reminder messages proven idempotent (zero duplicates) against real Postgres 17.
- [x] Chromium `tests/layout_lint.js` green with 0 findings across 390/768/1280 px on `/inbox`, `/inbox/{id}`, and `/inbox/settings`.

## 8. Stop and ask

- Any layout-lint finding or ambiguous provider retry risk.

## 9. Report

Written in `docs/tasks/2155-report.md`.
