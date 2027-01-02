# 2185: Archive Meta CAPI Phase B — remove no-op `meta_capi` drain handler and compose env vars

Status: todo
Depends on: 2180 (and owner `.env` cut removing `meta_capi`) | Base commit: ce0437133 | Branch: task/2185-remove-meta-capi-drain-handler
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Complete Meta CAPI retirement (Wave 1 Step 2B of [go-simplification-jan2027](../plans/go-simplification-jan2027.md)) by deleting the temporary `"meta_capi"` no-op drain handler, its interval and `jobs/queue.go` label, and the 4 `UBYHOST_META_*` lines in `deploy/lightsail/docker-compose.yml`. Only run after `2180` is live in production and `meta_capi` has been removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in `.env` (making `2180` the rollback target).

## 2. Context

- After `2180` and the owner `.env` cut:
  - `go/cmd/ubyhost-web/register_jobs.go` holds `"meta_capi": true` in `drainedJobKinds`, `"meta_capi": 10` in `jobIntervals`, and the no-op `"meta_capi"` entry in `jobHandlers`.
  - `go/cmd/ubyhost-web/register_scheduler_test.go` line 11 still has `,meta_capi` in `allQueued`.
  - `go/cmd/ubyhost-web/job_config_test.go` has `TestValidateJobConfigDrainedMetaCapi`.
  - `go/internal/jobs/queue.go` line 130 has `"meta_capi": "Meta conversion sending",`.
  - `deploy/lightsail/docker-compose.yml` lines 247-250 have:
    ```yaml
          UBYHOST_META_ACCESS_TOKEN:
          UBYHOST_META_DATASET_ID:
          UBYHOST_META_GRAPH_VERSION:
          UBYHOST_META_TEST_EVENT_CODE:
    ```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `"meta_capi"` from `drainedJobKinds` (leave empty map `map[string]bool{}` for `2182`), remove `"meta_capi": 10` from `jobIntervals`, and remove the `"meta_capi"` no-op handler from `jobHandlers` |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | Remove `,meta_capi` from `allQueued` |
| `go/cmd/ubyhost-web/job_config_test.go` | edit | Remove `TestValidateJobConfigDrainedMetaCapi` |
| `go/internal/jobs/queue.go` | edit | Remove `"meta_capi": "Meta conversion sending",` from `jobNames` |
| `deploy/lightsail/docker-compose.yml` | edit | Remove the 4 `UBYHOST_META_*` lines from `ubyhost-go.environment` |

No other file may change.

## 4. Steps

1. Edit `go/cmd/ubyhost-web/register_jobs.go`:
   - Change `var drainedJobKinds = map[string]bool{"meta_capi": true}` to `var drainedJobKinds = map[string]bool{}`.
   - Remove `"meta_capi": 10, ` from `jobIntervals`.
   - Remove the `"meta_capi": func(context.Context) (int, error) { return 0, nil },` entry from `jobHandlers`.
2. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`: remove `,meta_capi` from `allQueued`.
3. Edit `go/cmd/ubyhost-web/job_config_test.go`: remove `TestValidateJobConfigDrainedMetaCapi`.
4. Edit `go/internal/jobs/queue.go`: remove `"meta_capi":        "Meta conversion sending",` from `jobNames`.
5. Edit `deploy/lightsail/docker-compose.yml`: remove `UBYHOST_META_ACCESS_TOKEN:`, `UBYHOST_META_DATASET_ID:`, `UBYHOST_META_GRAPH_VERSION:`, and `UBYHOST_META_TEST_EVENT_CODE:`.
6. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/internal/ubyport/`
- `go/internal/posthog/`
- `go/internal/signup/` and `go/internal/retention/` (`ad_click` stays live)
- `go/internal/web/public/` and `migrations_pg/`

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
rg -n '"meta_capi"|UBYHOST_META_' go/cmd go/internal/scheduler go/internal/jobs deploy/lightsail/docker-compose.yml 2>&1 | tail -30
```
Expected: no matches (ignoring generic test literals in `queue_test.go` if any).

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `"meta_capi"` no-op handler, interval, and `jobNames` label removed; `go build ./cmd/ubyhost-web` succeeds.
- [ ] All 3 Go test packages in §6 pass with 0 failures.
- [ ] All 4 `UBYHOST_META_*` lines removed from `deploy/lightsail/docker-compose.yml`.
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

Write `docs/tasks/2185-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/register_jobs.go`
- `deploy/lightsail/docker-compose.yml`

## Owner steps

1. Confirm `meta_capi` has already been removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env` (and any `UBYHOST_META_*` lines removed) before merging and deploying.
2. Merge PR on green via `scripts/merge-pr-on-green.sh`, confirm staging deploy + rollback to `2180`, then deploy to production.
