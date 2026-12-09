# Brief 2145 — 15-minute default iCal poll interval & debounced background sync on login / Dashboard / Calendar open

Status: done

## 1. Objective
Reduce lag for last-minute OTA bookings arriving via iCal by lowering the default `UBYHOST_ICAL_POLL_MINUTES` from 60 to 15 and triggering a non-blocking, 5-minute-debounced per-owner background sync on login and Dashboard/Calendar open.

## 2. Context
`UBYHOST_ICAL_POLL_MINUTES` defaulted to 60 minutes, leaving last-minute bookings unseen for up to an hour even though `go/internal/ical/` already supports HTTP `ETag`/`Last-Modified` (`304 Not Modified`) and fetches off DB connections.

## 3. Files
- `go/internal/scheduler/scheduler.go`
- `go/internal/scheduler/parity_test.go`
- `go/cmd/ubyhost-web/register_jobs.go`
- `go/internal/web/customers/ops.go`
- `go/internal/web/customers/ops_test.go`
- `go/internal/web/auth/opspage/data.go`
- `go/internal/web/auth/opspage/testdata/admin_operations_golden.json`
- `go/internal/web/settings/data.go`
- `go/internal/web/onboarding/wizard_step.go`
- `go/internal/ical/bgsync.go`
- `go/internal/ical/bgsync_test.go`
- `go/internal/web/auth/finish.go`
- `go/internal/web/hostweb/dashboard.go`
- `docs/ENVIRONMENT.md`
- `deploy/lightsail/.env.example`

## 4. Steps
1. Change default `UBYHOST_ICAL_POLL_MINUTES` from `60` to `15` across Go scheduler, jobs, ops, settings, onboarding, `docs/ENVIRONMENT.md`, and `deploy/lightsail/.env.example`, updating default-asserting tests.
2. Implement `go/internal/ical/bgsync.go` (`BgSyncer` + `TriggerOwnerBackgroundSync`) with 5m per-owner cooldown, in-flight deduplication, 45s bounded timeout, panic recovery, and `UBYHOST_DISABLE_BG_SYNC=1` opt-out.
3. Wire `ical.TriggerOwnerBackgroundSync` into `auth/finish.go` (`startSession`) and `hostweb/dashboard.go` (`DashboardHandler`, when `data.FeedCount > 0 && !host.Impersonating`).
4. Add unit tests in `go/internal/ical/bgsync_test.go`.

## 5. Do not touch
- `go/internal/ical/syncall.go` and `go/internal/ical/syncowner.go` reconciliation logic.
- Database schema or migrations.

## 6. Commands
- `cd go && go test ./internal/ical/... ./internal/scheduler/... ./internal/web/auth/... ./internal/web/hostweb/... ./internal/web/customers/... ./internal/web/settings/... ./internal/web/onboarding/... ./cmd/ubyhost-web/... -count=1 | tail -30`

## 7. Acceptance
- Default `UBYHOST_ICAL_POLL_MINUTES` is 15 everywhere.
- Background sync is non-blocking, deduplicated per owner, cools down for 5 minutes (including after errors), recovers panics, and does not run during admin impersonation.
- All Go tests pass.

## 8. Stop and ask
If changing the default interval breaks production heartbeat or ops alerts outside the listed test files.

## 9. Report
Write `docs/tasks/2145-report.md`.
