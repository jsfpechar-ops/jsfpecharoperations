# 2182: Archive Web Push Phase A — unschedule `push`, remove routes & `/settings/phone` push UI, keep no-op drain handler

Status: todo
Depends on: 2185 | Base commit: ce0437133 | Branch: task/2182-archive-web-push-job-and-routes
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Stop scheduling `"push"` (10,094 wasted runs/week = 56% of production jobs), delete `go/internal/pushweb`, `go/internal/pushsend`, and `go/internal/webpush`, remove the 5 `/account/push/*` routes and `/settings/phone` push UI, and pin `UBYHOST_WEB_PUSH: "0"` in compose — while keeping a **no-op `"push"` drain handler** in `register_jobs.go` (`drainedJobKinds`) as Wave 1 Step 3A of [go-simplification-jan2027](../plans/go-simplification-jan2027.md). Keeping the no-op handler makes this cut **100% reversible with zero `.env` job-kind edits** and drains any pending/leased `"push"` rows to `done_at`. All SES filing, cancellation, and door-code email alerts stay untouched.

## 2. Context

- Owner decision (2026-12-30, revised 2027-01-02): retire Web Push in reversible steps; keep AWS SES email alerts and the PWA install card on `/settings/phone`.
- **Critical push-default guard:** `go/internal/ubyport/notify.go` lines 107–113 treat an unset `UBYHOST_WEB_PUSH` as **enabled**. Pin `UBYHOST_WEB_PUSH: "0"` in `deploy/lightsail/docker-compose.yml` (and keep `UBYHOST_WEB_PUSH=0` in `.env`) until Tier-A brief `2187` removes `ubyport.QueuePush` and its `calendar`/`doorcodes` callers.
- `go/cmd/ubyhost-web/register_jobs.go`: remove `pushsend` import, add `"push": true` to `drainedJobKinds`, keep `"push": 1` in `jobIntervals`, and replace `"push"` handler body with `func(context.Context) (int, error) { return 0, nil }`.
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
- `go/internal/scheduler/scheduler.go` line 131: `{Kind: "push", Every: 1 * m},`.
- `go/internal/scheduler/scheduler_test.go`:
  - `TestFirstRuns` line 119: remove `"push": start.Add(time.Minute),`.
  - `TestCoalesceAfterAStall` (after `2180`): change `len(got) != 9` → `8`, remove `"push"` from `seen` slice and the `push := byKind(t, plan, "push")` check (keep `"submit"` check).
  - `TestSetupNeedsEveryKindQueued` (after `2180`): remove `,push` from `all`, change `len(plan) != 14` → `13`.
  - `TestRunEnqueuesAndStops` lines 218 & 237: switch synthetic kind from `"push"` to `"mail"`.
- `go/cmd/ubyhost-web/register_scheduler_test.go`: keep `,push` in `allQueued` during Phase A; in `TestSchedulerTaskSetup` lines 34–35, test missing `"posthog"` instead of `"push"` (since `"push"` is no longer in `scheduler.Plan`).
- `go/cmd/ubyhost-web/job_config_test.go`:
  - In `TestValidateJobConfigSchedulerMissingQueued` lines 51–65, test missing `"posthog"` instead of `"push"`.
  - Add `TestValidateJobConfigDrainedPush` proving `validateJobConfig` succeeds both with `,push` in `UBYHOST_GO_JOB_KINDS`/`UBYHOST_JOB_QUEUE_KINDS` and without it.
- `go/cmd/ubyhost-web/register_web_settings_security_test.go` line 19: remove `{http.MethodPost, "/account/push/devices/7/delete", "POST /account/push/devices/{id}/delete"},`.
- `go/internal/web/settings/phone.go`: remove `pushsend` import, `pushDevicesSQL`, and `webPushOn`; have `loadPhone` set `p.Phone = &PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}` so `/settings/phone` keeps `#settings-install` and hides `#settings-alerts` cleanly without template edits.
- `go/internal/web/settings/security_phone_test.go`: update phone assertions so `#settings-install` renders and `#settings-alerts` / `data-push-key` / `/account/push/devices/` never render.
- `go/internal/web/customers/ops.go` line 47, `ops_test.go` line 127, `go/internal/web/auth/opspage/data.go` line 145: remove `"push"`.
- `go/internal/web/auth/opspage/testdata/admin_operations_golden.json`: remove the 10-line `Urgent alerts` / `Naléhavá upozornění` / `Cảnh báo khẩn` row in all 5 cases. **Note:** in the 3 `full` cases `"push"` is `OK` (so job-problem counts stay `"9"`), while in the 2 `users` (empty) cases `"push"` is `Late` (so both job-problem counts decrement `"13"` → `"12"`).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pushweb/` | delete | Remove entire package |
| `go/internal/pushsend/` | delete | Remove entire package |
| `go/internal/webpush/` | delete | Remove entire package |
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `pushsend` import; set `drainedJobKinds = map[string]bool{"push": true}`; keep `"push": 1` in `jobIntervals` and replace `"push"` handler with no-op `func(context.Context) (int, error) { return 0, nil }` |
| `go/cmd/ubyhost-web/register_web.go` | edit | Remove `pushsend`/`pushweb` imports and the 5 `/account/push/*` routes |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | In `TestSchedulerTaskSetup`, test missing `"posthog"` instead of `"push"` (keep `,push` in `allQueued` for Phase A) |
| `go/cmd/ubyhost-web/job_config_test.go` | edit | Switch `TestValidateJobConfigSchedulerMissingQueued` to `"posthog"`; add `TestValidateJobConfigDrainedPush` |
| `go/cmd/ubyhost-web/register_web_settings_security_test.go` | edit | Remove `/account/push/devices/7/delete` route assertion |
| `go/internal/scheduler/scheduler.go` | edit | Remove `{Kind: "push", Every: 1 * m},` from `Plan` |
| `go/internal/scheduler/scheduler_test.go` | edit | Update counts (`9` → `8`, `14` → `13`), remove `"push"` expectations, switch `TestRunEnqueuesAndStops` to `"mail"` |
| `go/internal/web/customers/ops.go` | edit | Remove `"push": 1,` from `jobIntervals` |
| `go/internal/web/customers/ops_test.go` | edit | Remove `"push"` from fresh-jobs seed slice |
| `go/internal/web/auth/opspage/data.go` | edit | Remove `{"push", 1},` from `jobIntervals` |
| `go/internal/web/auth/opspage/testdata/admin_operations_golden.json` | edit | Remove the 10-line `push` `<tr>` row in all 5 cases; decrement both job-problem counters by 1 **only** in the 2 `users` cases where the row's badge is `ui-badge-attention` (`"13"` → `"12"`) |
| `go/internal/web/settings/phone.go` | edit | Remove `pushsend` import, `pushDevicesSQL`, and `webPushOn`; populate `&PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}` |
| `go/internal/web/settings/security_phone_test.go` | edit | Expect `#settings-install` and never `#settings-alerts`, `data-push-key`, or `/account/push/devices/` |
| `deploy/lightsail/docker-compose.yml` | edit | Set `UBYHOST_WEB_PUSH: "0"` (pins `ubyport.QueuePush` off until `2187`) |

No other file may change.

## 4. Steps

1. Delete `go/internal/pushweb/`, `go/internal/pushsend/`, and `go/internal/webpush/` (`git rm -r go/internal/pushweb go/internal/pushsend go/internal/webpush`).
2. Edit `go/cmd/ubyhost-web/register_jobs.go` and `go/cmd/ubyhost-web/register_web.go`:
   - In `register_jobs.go`: remove `pushsend` import, set `drainedJobKinds = map[string]bool{"push": true}`, keep `"push": 1` in `jobIntervals`, replace `"push"` handler with `func(context.Context) (int, error) { return 0, nil }`.
   - In `register_web.go`: remove `pushsend`/`pushweb` imports and the 5 `/account/push/*` handlers.
3. Edit `go/internal/scheduler/scheduler.go` and `go/internal/scheduler/scheduler_test.go` per §2–§3.
4. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`, `job_config_test.go`, and `register_web_settings_security_test.go` per §2–§3.
5. Edit `go/internal/web/customers/ops.go`, `ops_test.go`, and `go/internal/web/auth/opspage/data.go` to remove `"push"`.
6. Update `go/internal/web/auth/opspage/testdata/admin_operations_golden.json` deterministically with Python:
   ```bash
   python3 - <<'PY'
   import json
   p = "go/internal/web/auth/opspage/testdata/admin_operations_golden.json"
   with open(p) as f:
       data = json.load(f)
   labels = {"Urgent alerts", "Naléhavá upozornění", "Cảnh báo khẩn"}
   for c in data["cases"]:
       lines = c["lines"]
       idx = next(i for i, l in enumerate(lines) if l in labels)
       row = lines[idx - 2 : idx + 8]
       assert row[0] == "<tr class=ui-row>" and lines[idx + 8] == "<tr class=ui-row>"
       was_late = "<span class=ui-badge ui-badge-attention>" in row
       del lines[idx - 2 : idx + 8]
       if was_late:
           for anchor, offset in (("<a class=ops-health-tile ops-health-tile-danger href=#ops-jobs>", 2), ("<span class=help-tip-body id=ops-jobs-help>", 4)):
               ai = lines.index(anchor)
               lines[ai + offset] = str(int(lines[ai + offset]) - 1)
   with open(p, "w") as f:
       json.dump(data, f, indent=1, ensure_ascii=False)
       f.write("\n")
   PY
   ```
7. Edit `go/internal/web/settings/phone.go` and `go/internal/web/settings/security_phone_test.go` per §2–§3.
8. Edit `deploy/lightsail/docker-compose.yml`: change bare `UBYHOST_WEB_PUSH:` to `UBYHOST_WEB_PUSH: "0"`.
9. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/internal/ubyport/`, `go/internal/calendar/`, `go/internal/doorcodes/` (Tier A — SES alerts stay untouched; `QueuePush` removed in `2187`)
- `go/internal/jobs/queue.go`, `go/cmd/ubyhost-web/main_test.go`, `go/cmd/ubyhost-web/register_job_workspace_export_test.go` (cleaned up in Phase B `2186`)
- `go/internal/retention/` and `migrations_pg/` (`push_outbox`/`push_subscription` tables are not dropped in Wave 1)
- `go/internal/web/public/` and `go/internal/web/settings/templates/`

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
- [ ] `"push"` is removed from `scheduler.Plan`, `ops.go`, `opspage/data.go` (+ `admin_operations_golden.json` updated), and `/account/push/*` routes are removed.
- [ ] No-op `"push"` drain handler remains in `register_jobs.go` (`drainedJobKinds`), and `TestValidateJobConfigDrainedPush` proves startup passes both with and without `push` in `.env`.
- [ ] `/settings/phone` still renders `#settings-install` and never renders `#settings-alerts`.
- [ ] `deploy/lightsail/docker-compose.yml` sets `UBYHOST_WEB_PUSH: "0"`.
- [ ] All 6 Go test packages in §6 pass with 0 failures and `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt or golden-JSON assertion fails;
- a test fails twice;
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
- `go/internal/web/settings/phone.go`
- `deploy/lightsail/docker-compose.yml`

## Owner steps

1. Merge PR on green via `scripts/merge-pr-on-green.sh` (confirm CI `go` and `go-layout-lint` pass, including `/settings/phone` layout lint).
2. Confirm `UBYHOST_WEB_PUSH=0` is set in staging and production `.env` (do **not** unset it), deploy with **unchanged `UBYHOST_GO_JOB_KINDS`/`UBYHOST_JOB_QUEUE_KINDS`**, and verify rollback works on staging.
3. During soak, confirm SES filing, cancellation, and door-code email alerts work and `SELECT count(*) FROM job WHERE kind='push' AND done_at IS NULL AND dead_at IS NULL` is `0`.
4. Only then remove `push` from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env` (keeping `UBYHOST_WEB_PUSH=0`) before running Phase B (`2186`).
