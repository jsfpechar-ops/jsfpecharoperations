# 2182: Archive Web Push job, routes, and `/settings/phone` push UI

Status: todo
Depends on: 2181 | Base commit: da49042f5 | Branch: task/2182-archive-web-push-job-and-routes
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Remove the Web Push delivery packages (`go/internal/pushweb`, `go/internal/pushsend`, `go/internal/webpush`), the 1-minute `"push"` background job (10,094 wasted runs/week = 56% of all production jobs), the 5 `/account/push/*` routes, and the push UI loader in `/settings/phone` as Wave 1 of [go-simplification-jan2027](../plans/go-simplification-jan2027.md). Tier-A `ubyport.QueuePush` is left untouched here and removed in its own dedicated Tier-A follow-up (`2183`); setting `UBYHOST_WEB_PUSH=0` in `.env` keeps it a strict no-op.

## 2. Context

- Owner decision (2026-12-30): remove Web Push (we use AWS SES for alerts), keep PWA install card on `/settings/phone`.
- Production audit (2026-12-30): only 2 stale `push_subscription` rows (last seen 2026-11-04), yet `"push"` runs every 1 minute (10,094 runs in 7 days).
- Do NOT touch `go/internal/ubyport/` or `go/internal/calendar/` or `go/internal/doorcodes/` in this brief (Tier A separation — handled in `2183`).
- `go/cmd/ubyhost-web/register_jobs.go` (after `2180`):
  - import `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pushsend"`
  - `"push": 1` in `jobIntervals`
  - `"push": func(ctx context.Context) (int, error) { ... }` in `jobHandlers`
- `go/cmd/ubyhost-web/register_web.go` lines 17-18 and 35-39:
  ```go
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pushsend"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pushweb"
  ```
  ```go
  	mux.Handle("POST /account/push/subscribe", m.wrap("/account/push/subscribe", pushweb.SubscribeHandler(pool, os.Getenv, time.Now)))
  	mux.Handle("POST /account/push/refresh", m.wrap("/account/push/refresh", pushweb.RefreshHandler(pool, os.Getenv, time.Now)))
  	mux.Handle("POST /account/push/unsubscribe", m.wrap("/account/push/unsubscribe", pushweb.UnsubscribeHandler(pool, os.Getenv, time.Now)))
  	mux.Handle("POST /account/push/devices/{id}/delete", m.wrap("/account/push/devices/{id}/delete", pushweb.DeviceDeleteHandler(pool, os.Getenv, time.Now)))
  	mux.Handle("POST /account/push/test", m.wrap("/account/push/test", pushweb.TestHandler(&pushsend.Sender{Pool: pool, Getenv: os.Getenv, Now: time.Now}, os.Getenv, time.Now)))
  ```
- `go/internal/scheduler/scheduler.go` line 131:
  ```go
  		{Kind: "push", Every: 1 * m},
  ```
- `go/internal/scheduler/scheduler_test.go`:
  - `TestFirstRuns` line 119: `"push": start.Add(time.Minute),`
  - `TestCoalesceAfterAStall` (after `2180`: `len(got) != 9` → `8`, remove `"push"` from the `seen` slice and the `push := byKind(t, plan, "push")` check, keeping the `"submit"` next-run check!)
  - `TestSetupNeedsEveryKindQueued` (after `2180`: remove `,push` from `all`, change `len(plan) != 14` → `13`)
  - `TestRunEnqueuesAndStops` line 218: switch the synthetic test trigger kind from `"push"` to `"mail"` (or keep `"mail"` consistently in lines 218 & 237).
- `go/cmd/ubyhost-web/register_scheduler_test.go`:
  - `allQueued`: remove `,push`
  - `TestSchedulerTaskSetup` lines 34-35: test missing `"posthog"` instead of `"push"`.
- `go/cmd/ubyhost-web/job_config_test.go`:
  - Replace `,push` / `"push"` test cases with `,posthog` / `"posthog"` (same config validation behavior, valid active kind).
- `go/cmd/ubyhost-web/main_test.go`:
  - `TestParseGoKindsPush` (lines 111-119): change to test `"posthog"` (interval `15`) or remove the push-specific test.
  - `TestDuplicateJobKindFails` (line 224): change `registerJob("push", 1, ...)` to `registerJob("mail", 5, ...)`.
- `go/cmd/ubyhost-web/register_job_workspace_export_test.go`:
  - Replace `"push"` in test slices (lines 32-33, 44) with `"posthog"`.
- `go/cmd/ubyhost-web/register_web_settings_security_test.go` line 19:
  - Remove `{http.MethodPost, "/account/push/devices/7/delete", "POST /account/push/devices/{id}/delete"},`.
- `go/internal/web/settings/phone.go` lines 1-80:
  - Remove `pushsend` import, `pushDevicesSQL`, and `webPushOn`; have `loadPhone` simply populate `&PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}` (`PushAvailable` stays `false`, so the existing `/settings/phone` template keeps the PWA install card and omits `#settings-alerts` cleanly without any template edit).
- `go/internal/web/settings/security_phone_test.go`:
  - Update phone tests to assert `#settings-install` renders and `#settings-alerts` / `data-push-key` / `/account/push/devices/` are never rendered (regardless of `UBYHOST_WEB_PUSH`).
- `go/internal/jobs/queue.go` line 127: `"push": "urgent alerts",`
- `go/internal/web/customers/ops.go` line 47 & `ops_test.go` line 127 & `go/internal/web/auth/opspage/data.go` line 145: remove `"push"`.
- `deploy/lightsail/docker-compose.yml` line 290: `UBYHOST_WEB_PUSH:` (keep commented or set `UBYHOST_WEB_PUSH: "0"` until `2183` removes `ubyport.QueuePush` so `QueuePush` stays guaranteed off!).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pushweb/` | delete | Remove entire package |
| `go/internal/pushsend/` | delete | Remove entire package |
| `go/internal/webpush/` | delete | Remove entire package |
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `pushsend` import, `"push": 1` interval, and `"push"` handler |
| `go/cmd/ubyhost-web/register_web.go` | edit | Remove `pushsend`/`pushweb` imports and the 5 `/account/push/*` routes |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | Remove `,push` from `allQueued`; test missing `"posthog"` |
| `go/cmd/ubyhost-web/job_config_test.go` | edit | Test config checks with `"posthog"` instead of `"push"` |
| `go/cmd/ubyhost-web/main_test.go` | edit | Switch `TestParseGoKindsPush` & `TestDuplicateJobKindFails` from `"push"` to `"posthog"`/`"mail"` |
| `go/cmd/ubyhost-web/register_job_workspace_export_test.go` | edit | Replace `"push"` with `"posthog"` in test slices |
| `go/cmd/ubyhost-web/register_web_settings_security_test.go` | edit | Remove `/account/push/devices/7/delete` assertion |
| `go/internal/scheduler/scheduler.go` | edit | Remove `{Kind: "push", Every: 1 * m},` from `Plan` |
| `go/internal/scheduler/scheduler_test.go` | edit | Update counts (`9` → `8`, `14` → `13`) and remove `"push"` expectations |
| `go/internal/jobs/queue.go` | edit | Remove `"push"` from `jobNames` |
| `go/internal/web/customers/ops.go` | edit | Remove `"push": 1,` from `jobIntervals` |
| `go/internal/web/customers/ops_test.go` | edit | Remove `"push"` from fresh-jobs seed slice |
| `go/internal/web/auth/opspage/data.go` | edit | Remove `{"push", 1},` from `jobIntervals` |
| `go/internal/web/settings/phone.go` | edit | Remove `pushsend` import and DB query; return `&PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}` |
| `go/internal/web/settings/security_phone_test.go` | edit | Update `/settings/phone` assertions to expect no push section while keeping PWA install & passkey hint checks |
| `deploy/lightsail/docker-compose.yml` | edit | Set `UBYHOST_WEB_PUSH: "0"` (pins `ubyport.QueuePush` off until `2183`) |

No other file may change.

## 4. Steps

1. Delete `go/internal/pushweb/`, `go/internal/pushsend/`, and `go/internal/webpush/` (`git rm -r go/internal/pushweb go/internal/pushsend go/internal/webpush`).
2. Edit `go/cmd/ubyhost-web/register_jobs.go` and `go/cmd/ubyhost-web/register_web.go` to remove `pushsend`/`pushweb` imports, the `"push"` job interval & handler, and the 5 `/account/push/*` routes.
3. Edit `go/internal/scheduler/scheduler.go` and `go/internal/scheduler/scheduler_test.go` to remove `{Kind: "push", Every: 1 * m}` and update the test counts (`len(got) != 8`, `len(plan) != 13`, remove `"push"` assertions, use `"mail"` in `TestRunEnqueuesAndStops`).
4. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`, `job_config_test.go`, `main_test.go`, `register_job_workspace_export_test.go`, and `register_web_settings_security_test.go` as listed in §2–§3.
5. Edit `go/internal/jobs/queue.go`, `go/internal/web/customers/ops.go`, `go/internal/web/customers/ops_test.go`, and `go/internal/web/auth/opspage/data.go` to remove `"push"`.
   - Note: if `opspage` golden tests fail expecting `job_last_ok:push`, STOP (§8) and report rather than touching `opspage/testdata/`.
6. Edit `go/internal/web/settings/phone.go` so `loadPhone` removes `pushsend`, `pushDevicesSQL`, and `webPushOn`, leaving `p.Phone = &PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}`.
7. Edit `go/internal/web/settings/security_phone_test.go` to reflect that `/settings/phone` always shows `#settings-install` and never renders `#settings-alerts`, `data-push-key`, or `/account/push/devices/`.
8. Edit `deploy/lightsail/docker-compose.yml`: change bare `UBYHOST_WEB_PUSH:` to `UBYHOST_WEB_PUSH: "0"`.
9. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/internal/ubyport/` (Tier A — `QueuePush` removed in dedicated brief `2183`)
- `go/internal/calendar/` and `go/internal/doorcodes/` (handled in `2183`)
- `go/internal/retention/` and `migrations_pg/` (`push_outbox`/`push_subscription` tables dropped in Wave 4 / `00055`)
- `go/internal/web/public/` (legal/subprocessor golden fixtures)
- `go/internal/web/settings/templates/` (already hides `#settings-alerts` when `PushAvailable == false`)

## 6. Commands

```bash
cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... ./internal/web/settings/... -count=1 2>&1 | tail -30
```
Expected: `ok` for all 6 packages, 0 failures.

```bash
cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30
```
Expected: exit 0, no output.

```bash
rg -n 'internal/(pushweb|pushsend|webpush)' go 2>&1 | tail -30
```
Expected: no matches (comment in `stayfees/actions_test.go` is harmless).

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `go/internal/pushweb/`, `go/internal/pushsend/`, and `go/internal/webpush/` deleted and `go build ./cmd/ubyhost-web` succeeds.
- [ ] All 6 Go test packages in §6 pass with 0 failures.
- [ ] `"push"` is no longer scheduled or handled; `/account/push/*` routes are removed.
- [ ] `/settings/phone` still renders `#settings-install` (PWA install) and never renders `#settings-alerts`.
- [ ] `deploy/lightsail/docker-compose.yml` sets `UBYHOST_WEB_PUSH: "0"`.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice (especially `opspage` golden fixtures or `settings` layout tests);
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2182-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/register_jobs.go`
- `go/cmd/ubyhost-web/register_web.go`
- `go/internal/scheduler/scheduler.go`
- `go/internal/web/settings/phone.go`
- `deploy/lightsail/docker-compose.yml`

## Owner steps

1. Merge PR on green with `scripts/merge-pr-on-green.sh`.
2. Before deploying on Lightsail, edit `/opt/ubyhost/deploy/lightsail/.env` and remove `push` from both `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS`.
3. Deploy with `cd /opt/ubyhost/deploy/lightsail && ./scripts/deploy.sh` and confirm `/healthz` is `ok` and `/settings/phone` loads cleanly.
4. Note: UX gate applies if `/settings/phone` layout changes — confirm `test_go_pages_layout_lint_browser.py` passes in CI.
