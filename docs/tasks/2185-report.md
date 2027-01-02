# 2185 report: remove meta_capi drain handler and compose env vars

Status: review

## 1. Files changed

- `go/cmd/ubyhost-web/register_jobs.go`: `drainedJobKinds` is now an empty map, `"meta_capi": 10` removed from `jobIntervals`, no-op `"meta_capi"` handler removed from `jobHandlers`.
- `go/cmd/ubyhost-web/register_scheduler_test.go`: `,meta_capi` removed from `allQueued`.
- `go/cmd/ubyhost-web/job_config_test.go`: `TestValidateJobConfigDrainedMetaCapi` removed (`strings` and `os` imports are still used).
- `go/internal/jobs/queue.go`: `"meta_capi"` label removed from `jobNames`.
- `go/internal/jobs/queue_test.go`: `"meta_capi"` removed from the `kinds` slice in `TestJobNamesCoverAllKinds` (orchestrator-approved, see §4).
- `deploy/lightsail/docker-compose.yml`: 4 `UBYHOST_META_*` lines removed from `ubyhost-go.environment`.
- `docs/tasks/2185-report.md`: this report.

`git diff --stat origin/main`: 7 files changed, 62 insertions(+), 29 deletions(-).

## 2. Commands (last 5 lines of output)

`cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... -count=1`: exit 0

    ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	2.094s
    ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/scheduler	0.155s
    ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs	0.011s

`cd go && go build ./cmd/ubyhost-web`: exit 0, no output.

`rg -n '"meta_capi"|UBYHOST_META_' go/cmd go/internal/scheduler go/internal/jobs deploy/lightsail/docker-compose.yml`: matches only in `go/internal/jobs/queue_test.go` lines 65, 72, 74 (generic test literals, left untouched as §6 notes). No matches in the compose file or `go/cmd`, `go/internal/scheduler`.

`python3 scripts/context_lint.py`: `context lint: OK` (the WARN list is pre-existing; `next free: task 2187 | goose migration 00055`).

## 3. Section 7 ticks

- [x] `"meta_capi"` no-op handler, interval, and `jobNames` label removed; `go build ./cmd/ubyhost-web` succeeds.
- [x] All 3 Go test packages pass.
- [x] All 4 `UBYHOST_META_*` lines removed from `deploy/lightsail/docker-compose.yml`.
- [x] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 4. Deviations

- Orchestrator-approved edit to `go/internal/jobs/queue_test.go` (outside brief §3): in `TestJobNamesCoverAllKinds`, `"meta_capi"` removed from `kinds` so it matches the 14 remaining `jobNames` entries. This clears the blocker from the previous session.

Done: steps 1 to 6. Left: none.

## 5. Questions

- None. The open question about adding `queue_test.go` to brief §3 is resolved by the orchestrator approval in §4.

## 6. Owner steps left

1. Confirm `meta_capi` is removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env`, and that the `UBYHOST_META_*` lines are gone, before merging (brief owner step 1).
2. Keep this PR a draft until the `2180` soak and the `.env` cut are done. Merge only on green via `scripts/merge-pr-on-green.sh`.
