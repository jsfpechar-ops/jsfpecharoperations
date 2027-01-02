# 2186: Archive Web Push Phase B — remove no-op `push` drain handler and test fixtures

Status: todo
Depends on: 2182 (and owner `.env` cut removing `push` while keeping `UBYHOST_WEB_PUSH=0`) | Base commit: ce0437133 | Branch: task/2186-remove-web-push-drain-handler
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Complete Web Push job cleanup (Wave 1 Step 3B of [go-simplification-jan2027](../plans/go-simplification-jan2027.md)) by deleting the temporary `"push"` no-op drain handler, `drainedJobKinds`, `"push"` in `go/internal/jobs/queue.go`, and remaining `"push"` test fixtures. Keep `UBYHOST_WEB_PUSH: "0"` pinned in `deploy/lightsail/docker-compose.yml` until Tier-A brief `2187` removes `ubyport.QueuePush`.

## 2. Context

- Only run after `2182` is live in production and `push` has been removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in `.env` (making `2182` the rollback target, which already boots without `push` in `.env`).
- Remaining `"push"` job references after `2182`:
  - `go/cmd/ubyhost-web/register_jobs.go`: `drainedJobKinds`, `"push": 1` in `jobIntervals`, and no-op `"push"` entry in `jobHandlers`.
  - `go/cmd/ubyhost-web/register_scheduler_test.go`: `,push` in `allQueued` and `if drainedJobKinds[kind] { continue }` in `TestSchedulerCoversEveryGoKind`.
  - `go/cmd/ubyhost-web/job_config_test.go`: `TestValidateJobConfigQueueMissingGoKind` (lines 24–36, uses `,push`), `TestValidateJobConfigGoOutsideQueue` (lines 38–48, uses `"push"`), and `TestValidateJobConfigDrainedPush`.
  - `go/cmd/ubyhost-web/main_test.go`: `TestParseGoKindsPush` (lines 111–119) and `TestDuplicateJobKindFails` (line 224, `registerJob("push", 1, ...)`).
  - `go/cmd/ubyhost-web/register_job_workspace_export_test.go`: `"push"` in lines 32–33 and 44.
  - `go/internal/jobs/queue.go` line 127: `"push": "urgent alerts",`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `drainedJobKinds`, `"push": 1` from `jobIntervals`, and the `"push"` no-op handler from `jobHandlers` |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | Remove `,push` from `allQueued` and remove the `drainedJobKinds` check from `TestSchedulerCoversEveryGoKind` |
| `go/cmd/ubyhost-web/job_config_test.go` | edit | Switch `TestValidateJobConfigQueueMissingGoKind` and `TestValidateJobConfigGoOutsideQueue` from `"push"` to `"posthog"`; remove `TestValidateJobConfigDrainedPush` |
| `go/cmd/ubyhost-web/main_test.go` | edit | Switch `TestParseGoKindsPush` to `TestParseGoKindsPosthog` (`"posthog"`, interval `15`) and `TestDuplicateJobKindFails` to `"mail"` (interval `5`) |
| `go/cmd/ubyhost-web/register_job_workspace_export_test.go` | edit | Replace `"push"` with `"posthog"` in test slices |
| `go/internal/jobs/queue.go` | edit | Remove `"push": "urgent alerts",` from `jobNames` |

No other file may change.

## 4. Steps

1. Edit `go/cmd/ubyhost-web/register_jobs.go`: delete `drainedJobKinds`, remove `"push": 1, ` from `jobIntervals`, and remove the `"push"` no-op handler entry.
2. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`: remove `,push` from `allQueued` and remove `if drainedJobKinds[kind] { continue }` from `TestSchedulerCoversEveryGoKind`.
3. Edit `go/cmd/ubyhost-web/job_config_test.go`: replace `,push` / `"push"` with `,posthog` / `"posthog"` in `TestValidateJobConfigQueueMissingGoKind` and `TestValidateJobConfigGoOutsideQueue`, and delete `TestValidateJobConfigDrainedPush`.
4. Edit `go/cmd/ubyhost-web/main_test.go`: change `TestParseGoKindsPush` to test `"posthog"` (interval `15`) and `TestDuplicateJobKindFails` to `registerJob("mail", 5, ...)`.
5. Edit `go/cmd/ubyhost-web/register_job_workspace_export_test.go`: replace `"push"` with `"posthog"` in lines 32–33 and 44.
6. Edit `go/internal/jobs/queue.go`: remove `"push": "urgent alerts",` from `jobNames`.
7. Run §6 commands and commit cleanly.

## 5. Do not touch

- `deploy/lightsail/docker-compose.yml` (keep `UBYHOST_WEB_PUSH: "0"` pinned until Tier-A `2187` removes `ubyport.QueuePush`)
- `go/internal/ubyport/`, `go/internal/calendar/`, `go/internal/doorcodes/` (Tier A — handled in `2187`)
- `go/internal/retention/` and `migrations_pg/`

## 6. Commands

```bash
cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... -count=1 2>&1 | tail -30
```
Expected: `ok` for all 3 packages, 0 failures.

```bash
cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30
```
Expected: exit 0, no output.

```bash
rg -n '"push"' go/cmd/ubyhost-web go/internal/scheduler go/internal/jobs 2>&1 | tail -30
```
Expected: no matches (ignoring generic queue unit-test strings in `queue_test.go` if any).

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `"push"` no-op handler, `drainedJobKinds`, interval, and `jobNames` entry removed; `go build ./cmd/ubyhost-web` succeeds.
- [ ] All 3 Go test packages in §6 pass with 0 failures.
- [ ] `UBYHOST_WEB_PUSH: "0"` remains untouched in `deploy/lightsail/docker-compose.yml`.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2186-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/register_jobs.go`
- `go/internal/jobs/queue.go`

## Owner steps

1. Confirm `push` has already been removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env` (with `UBYHOST_WEB_PUSH=0` still set) before merging and deploying.
2. Merge PR on green via `scripts/merge-pr-on-green.sh`, confirm staging deploy + rollback to `2182`, then deploy to production.
3. Next: draft and execute Tier-A brief `2187` to remove `ubyport.QueuePush` and its `calendar`/`doorcodes` callers while verifying SES email alerts.
