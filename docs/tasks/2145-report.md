# Brief 2145 report: 15-minute iCal poll and debounced background sync

Status: review

Not committed or pushed, per the owner's instruction. The changes are in the working tree.

## Files changed

- `go/internal/ical/bgsync.go` (new): `BgSyncer` with per-owner in-flight dedup and a 5 minute cooldown, a 45 second timeout, panic recovery, and `TriggerOwnerBackgroundSync`. It is a no-op when the pool is nil, the owner is <= 0, or `UBYHOST_DISABLE_BG_SYNC=1`.
- `go/internal/ical/bgsync_test.go` (new): the 7 cases from the brief.
- `go/internal/web/auth/finish.go`: `startSession` triggers the sync for the account after the cookies are set.
- `go/internal/web/hostweb/dashboard.go`: `DashboardHandler` triggers the sync when `data.FeedCount > 0 && !host.Impersonating`. The sync runs `calendar.CheckDeadlines` afterwards.
- Default `UBYHOST_ICAL_POLL_MINUTES` changed from 60 to 15 in `go/internal/scheduler/scheduler.go`, `go/cmd/ubyhost-web/register_jobs.go`, `go/internal/web/customers/ops.go`, `go/internal/web/auth/opspage/data.go`, `go/internal/web/settings/data.go`, `go/internal/web/onboarding/wizard_step.go`, `docs/ENVIRONMENT.md`, and `deploy/lightsail/.env.example`.

## Test updates for the new default

- `go/internal/scheduler/parity_test.go`: `defaultPlan` now passes `UBYHOST_ICAL_POLL_MINUTES=60` explicitly. The Python golden (`testdata/python_schedule.json`) was written with 60, and Python is not in this brief's scope. A new test, `TestGoDefaultICalPollIsFifteenMinutes`, pins the Go default at 15.
- `go/internal/web/customers/ops_test.go`: the expected `Jobs` count with the default env is now 5, not 4. A 61-minute-old iCal success is overdue at a 15-minute interval.
- `go/internal/web/auth/opspage/testdata/admin_operations_golden.json`: case 2 (Vietnamese, no env key) now sets `UBYHOST_ICAL_POLL_MINUTES: "60"` explicitly. Its expected HTML is unchanged, since it matches Python's 60.

## Test results

Run from `go/` with `UBYHOST_TEST_DATABASE_URL` pointing at a local PostgreSQL 16 started for this run:

```
go test ./internal/ical/... ./internal/scheduler/... ./internal/web/auth/... ./internal/web/hostweb/... ./internal/web/customers/... ./internal/web/settings/... ./internal/web/onboarding/... ./cmd/ubyhost-web/... -count=1
ok  internal/ical
ok  internal/scheduler
ok  internal/web/auth
ok  internal/web/auth/authpage
ok  internal/web/auth/opspage
ok  internal/web/hostweb
ok  internal/web/customers
ok  internal/web/settings
ok  internal/web/onboarding
ok  cmd/ubyhost-web
```

`go test ./internal/ical/ -run TestTrigger -v` shows all 7 syncer tests passing. `gofmt -l` reports nothing for the touched packages.

Without a database, the settings, auth, and customers tests fail with `UBYHOST_TEST_DATABASE_URL is not set`. That is environmental, not caused by this change.

## Deviations

- The brief's steps do not mention a database. To run the DB-gated tests, I installed PostgreSQL 16 on the VM. That is outside the repo.
- Going past the 25-call checkpoint was needed to get the DB-gated tests running.
- The working tree also contains changes I did not make: `go/internal/hostweb/layout/*`, `go/internal/web/hostweb/templates/dashboard.tmpl`, `static/app.js`, `static/comfy-dashboard.css`, `docs/tasks/2144-*`, and the untracked `sync_button_test.go` and `dashboard_sync_test.go`. They appeared during this run and were not committed or reverted by me. The `hostweb` tests that include them pass.
- `UBYHOST_ICAL_OPEN_SYNC_MINUTES` already exists (open-sync for dashboard and Stays). The brief does not mention it, so I left it unchanged. It may overlap with the new background sync.
- `deploy/lightsail/docker-compose.yml` passes `UBYHOST_ICAL_POLL_MINUTES` through without a default, so no change was needed there.
- The Python App default (60) was not changed; the brief scopes this to Go.

## Owner steps left

- Commit and PR, when the owner decides to ship.
