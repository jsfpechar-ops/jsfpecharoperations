# 2180 report: Archive Meta CAPI Phase A

Status: review

## 1. Files changed (`git diff --stat origin/main`, at commit 34823462d)

```
docs/tasks/2180-report.md                          |  71 ++
go/cmd/ubyhost-web/job_config_test.go              |  17 +
go/cmd/ubyhost-web/register_jobs.go                |  13 +-
go/cmd/ubyhost-web/register_scheduler_test.go      |   3 +
go/internal/metacapi/send.go                       | 474 ---
go/internal/metacapi/send_test.go                  | 381 ---
go/internal/photosweep/db.go                       |   3 +-
go/internal/scheduler/scheduler.go                 |   1 -
go/internal/scheduler/scheduler_test.go            |   6 +-
go/internal/scheduler/testdata/python_schedule.json | 774 +--------------------
go/internal/web/auth/opspage/data.go               |   2 +-
go/internal/web/auth/opspage/testdata/admin_operations_golden.json |  70 +-
go/internal/web/customers/ops.go                   |   2 +-
go/internal/web/customers/ops_test.go              |   2 +-
14 files changed, 120 insertions(+), 1699 deletions(-)
```

## 2. Commands (last 5 lines each)

`cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... -count=1 2>&1 | tail -30`

```
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	2.132s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/scheduler	0.162s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs	0.008s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/customers	0.086s
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/auth/opspage	0.041s
```

`cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30` : exit 0, no output.

`rg -n 'internal/metacapi' go | tail -30` : exit 1, 0 matches.

`python3 scripts/context_lint.py 2>&1 | tail -30` : `context lint: OK` (warnings only, none from this change; `7 commit(s) touched go/ after the last status.md update` is the orchestrator's job).

## 3. Section 7 acceptance

- [x] `go/internal/metacapi/` deleted; `go build` succeeds.
- [x] `meta_capi` removed from `scheduler.Plan`, `customers/ops.go`, `opspage/data.go`; golden JSON updated in all 5 cases.
- [x] No-op `meta_capi` drain handler in `register_jobs.go` (`drainedJobKinds`); `TestValidateJobConfigDrainedMetaCapi` added.
- [x] All 5 Go test packages pass.
- [x] `context lint: OK`.

## 4. Deviations

- Step 1: `git add` on the deleted path failed. The `git rm` was already staged, so I committed it with `git commit`. Same content.
- Step 5: also changed the comment `the ten interval kinds` to `the nine interval kinds`, since the count changed. Not in the brief.
- Follow-up, approved by the orchestrator (outside §3):
  - `go/internal/scheduler/testdata/python_schedule.json`: removed the retired `meta_capi` entries (`job_intervals`, `job_kinds`, the `jobs` entry, and the six window entries). The file was hand-filtered, not regenerated; the round trip of the original through the same JSON layout was byte-identical before the edit. `parity_test.go` is unchanged, so the 14 remaining triggers are still checked in full. `App/scripts/scheduler_golden.py` was not touched.
  - `go/internal/photosweep/db.go`: reworded the comment that named the deleted `go/internal/metacapi/send.go`. `rg -n 'internal/metacapi' go` now returns 0 matches.
- Done: steps 1 to 8 and the follow-up fixes. §6 commands all green.

## 5. Questions

None.

## 6. Owner steps left

1. Merge on green via `scripts/merge-pr-on-green.sh` (confirm CI `opspage` `TestPageMatchesPython` passes against Postgres 17).
2. Deploy to staging, then production, with unchanged `.env`. Confirm rollback works.
3. After soak, check `SELECT count(*) FROM job WHERE kind='meta_capi' AND done_at IS NULL AND dead_at IS NULL` is 0. Then run brief 2185.
