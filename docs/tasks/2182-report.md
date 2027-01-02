# 2182 report: Archive Web Push Phase A

Status: blocked

## 1. Files changed (in scope)

- Deleted (git rm, earlier commit): `go/internal/pushweb/`, `go/internal/pushsend/`, `go/internal/webpush/`
- Earlier commit `e553fe739`: `register_jobs.go`, `register_web.go`, `register_scheduler_test.go`, `job_config_test.go`, `register_web_settings_security_test.go`, `scheduler.go`, `scheduler_test.go`, `customers/ops.go`, `ops_test.go`, `opspage/data.go`, `opspage/testdata/admin_operations_golden.json`, `settings/phone.go`, `deploy/lightsail/docker-compose.yml`
- This commit: `go/internal/web/settings/security_phone_test.go`. Push-on tests are now push-off: `#settings-install` renders, `#settings-alerts`, `data-push-key` and `/account/push/devices/` never render. `TestWebPushOn` is removed. `TestSettingsPhonePushRetired` covers `UBYHOST_WEB_PUSH` = "", 0, 1, true.

## 2. Commands (last lines)

Run with a local PostgreSQL 16 on port 55432 (`UBYHOST_TEST_DATABASE_URL=postgresql://postgres@127.0.0.1:55432/postgres`).

- `cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... ./internal/web/settings/... -count=1`:
  ```
  ok  	.../go/cmd/ubyhost-web	4.691s
  --- FAIL: TestPlanMatchesPythonAddJobCalls (0.00s)
      parity_test.go:91: go 13 triggers, python 14
  --- FAIL: TestFireTimesMatchAPScheduler (0.01s)
      parity_test.go:168: 2026-03-29T00:47:13.250000+00:00 push: go has only 0 fires
  FAIL	.../go/internal/scheduler	0.440s
  ok  	.../go/internal/jobs	4.345s
  ok  	.../go/internal/web/customers	14.609s
  ok  	.../go/internal/web/auth/opspage	3.569s
  ok  	.../go/internal/web/settings	14.782s
  FAIL
  ```
- `cd go && go build ./cmd/ubyhost-web`: exit 0, no output.
- `rg -n 'internal/(pushweb|pushsend|webpush)' go`: one match, the harmless comment at `go/internal/web/stayfees/actions_test.go:95`.
- `python3 scripts/context_lint.py`: `ERROR docs/context/architecture.md: path target missing: go/internal/pushsend/`, then `context lint: FAIL`. The WARN lines are pre-existing.

## 3. Blockers (outside brief section 3, not edited)

1. `go/internal/scheduler/parity_test.go` (lines 91 and 168). It compares the Go plan with `go/internal/scheduler/testdata/python_schedule.json`, which still lists the `push` job. The Python scheduler (`App/`) is unchanged in this brief, so the golden still has `push`. The Go plan no longer does. Owner or reviewer must choose: regenerate the golden without `push` (and accept it diverges from Python), or teach the parity test that `push` is intentionally absent.
2. `docs/context/architecture.md` line 28 still names `go/internal/pushsend/`. Lint fails on it.

Working tree note: during this run `docs/context/architecture.md` and `go/internal/scheduler/testdata/python_schedule.json` showed as modified in the working tree (mtimes 15:51 and 15:52 UTC). I did not edit them on purpose and could not identify the writer. Both are reverted to `HEAD` in this commit, so they are not part of the change.

## 4. Deviations

- VAPID keys are stored in the settings table (`web_push_vapid_private`), not in env vars, so the retired-push test varies only `UBYHOST_WEB_PUSH`.
- No template edit was needed: `group_phone.tmpl` already gates `#settings-alerts` on `.PushAvailable`, which `loadPhone` leaves false.

## 5. Questions

- Blocker 1: regenerate the Python golden without `push`, or change the parity test? Needs a decision.
- Blocker 2: may `docs/context/architecture.md` be edited in this PR (one-line removal of the `pushsend` reference)?

## 6. §7 acceptance

- [x] pushweb, pushsend, webpush deleted; `go build ./cmd/ubyhost-web` succeeds
- [x] `"push"` removed from `scheduler.Plan`, `ops.go`, `opspage/data.go`, golden JSON; `/account/push/*` routes removed
- [x] no-op `"push"` drain handler kept; `TestValidateJobConfigDrainedPush` added
- [x] `/settings/phone` renders `#settings-install` and never `#settings-alerts`
- [x] `docker-compose.yml` sets `UBYHOST_WEB_PUSH: "0"`
- [ ] all 6 Go packages pass (scheduler parity tests fail, blocker 1)
- [ ] `context_lint.py` reports OK (blocker 2)

## 7. Owner steps left

Unchanged from the brief. The PR stays draft until blockers 1 and 2 are settled. Keep `UBYHOST_WEB_PUSH=0` in `.env`, do not change job kinds, and hold `2186` until soak and the `.env` cut.
