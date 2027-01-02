# 2180 report: Archive Meta CAPI Phase A

Status: blocked

## 1. Files changed (`git diff --stat origin/main`)

```
go/cmd/ubyhost-web/job_config_test.go              |  17 +
go/cmd/ubyhost-web/register_jobs.go                |  13 +-
go/cmd/ubyhost-web/register_scheduler_test.go      |   3 +
go/internal/metacapi/send.go                       | 474 ---
go/internal/metacapi/send_test.go                  | 381 ---
go/internal/scheduler/scheduler.go                 |   1 -
go/internal/scheduler/scheduler_test.go            |   6 +-
go/internal/web/auth/opspage/data.go               |   2 +-
go/internal/web/auth/opspage/testdata/admin_operations_golden.json |  70 +--
go/internal/web/customers/ops.go                   |   2 +-
go/internal/web/customers/ops_test.go              |   2 +-
11 files changed, 42 insertions(+), 929 deletions(-)
```

## 2. Commands (last 5 lines each)

`cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... -count=1`

```
--- FAIL: TestPlanMatchesPythonAddJobCalls (0.00s)
    parity_test.go:91: go 14 triggers, python 15
--- FAIL: TestFireTimesMatchAPScheduler (0.02s)
    parity_test.go:168: 2026-03-29T00:47:13.250000+00:00 meta_capi: go has only 0 fires
FAIL
FAIL	.../go/internal/scheduler	0.094s
ok  	.../go/internal/web/customers	0.089s
ok  	.../go/internal/web/auth/opspage	0.051s
```
`cmd/ubyhost-web`, `jobs`, `customers`, `opspage`: ok. `scheduler`: FAIL (2 tests).

`cd go && go build ./cmd/ubyhost-web` : exit 0, no output.

`rg -n 'internal/metacapi' go` : expected no matches, got 1:
```
go/internal/photosweep/db.go:114:// (App/app/meta_capi.py), which go/internal/metacapi/send.go also ports as the
```

`python3 scripts/context_lint.py` : `context lint: OK`

## 3. Section 7 acceptance

- [x] `go/internal/metacapi/` deleted; `go build` succeeds.
- [x] `meta_capi` removed from `scheduler.Plan`, `customers/ops.go`, `opspage/data.go`; golden JSON updated in all 5 cases.
- [x] No-op `meta_capi` drain handler in `register_jobs.go` (`drainedJobKinds`); `TestValidateJobConfigDrainedMetaCapi` added.
- [ ] All 5 Go test packages pass (scheduler fails).
- [x] `context lint: OK`.

## 4. Deviations

- Step 1: `git add` on the deleted path failed. The `git rm` was already staged, so I committed it with `git commit`. Same content.
- Step 5: also changed the comment `the ten interval kinds` to `the nine interval kinds`, since the count changed. Not in the brief.
- Done: steps 1 to 7. Step 8 (§6 commands) run. Blocked at step 8.

## 5. Questions

1. `go/internal/scheduler/testdata/python_schedule.json` is a golden from the retired Python scheduler. It still lists `meta_capi` (lines 9, 26, 92, and six `"kind": "meta_capi"` blocks from line 945 on). Both parity tests fail because of it. Fix: remove those entries from the fixture. This file is outside §3, so I stopped. Confirm before I edit it.
2. `go/internal/photosweep/db.go:114` has a comment naming the deleted `go/internal/metacapi/send.go`. Fix: reword it. Also outside §3.

## 6. Owner steps left

1. After the fixture fix (question 1) and comment fix (question 2), rerun §6 and confirm green.
2. Merge on green via `scripts/merge-pr-on-green.sh` (confirm CI `opspage` `TestPageMatchesPython` passes against Postgres 17).
3. Deploy to staging, then production, with unchanged `.env`. Confirm rollback works.
4. After soak, check `SELECT count(*) FROM job WHERE kind='meta_capi' AND done_at IS NULL AND dead_at IS NULL` is 0. Then run brief 2185.
