# 2185 report: remove meta_capi drain handler and compose env vars

Status: blocked

## 1. Files changed

- `go/cmd/ubyhost-web/register_jobs.go`: `drainedJobKinds` is now an empty map, `"meta_capi": 10` removed from `jobIntervals`, no-op `"meta_capi"` handler removed from `jobHandlers`.
- `go/cmd/ubyhost-web/register_scheduler_test.go`: `,meta_capi` removed from `allQueued`.
- `go/cmd/ubyhost-web/job_config_test.go`: `TestValidateJobConfigDrainedMetaCapi` removed (`strings` and `os` imports are still used).
- `go/internal/jobs/queue.go`: `"meta_capi"` label removed from `jobNames`.
- `deploy/lightsail/docker-compose.yml`: 4 `UBYHOST_META_*` lines removed from `ubyhost-go.environment`.
- `docs/tasks/2185-report.md`: this report.

Steps 1 to 5 were applied in one pass and committed as one commit, not one commit per step.

## 2. Commands (last 5 lines of output)

`cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... -count=1`: FAIL (exit 1)

```
queue_test.go:290: jobNames has no entry for "meta_capi"
queue_test.go:294: jobNames has 14 entries, want 15
FAIL
FAIL	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs	0.011s
FAIL
```

`cmd/ubyhost-web` and `internal/scheduler` passed. `internal/jobs` failed.

`cd go && go build ./cmd/ubyhost-web`: exit 0, no output.

`rg -n '"meta_capi"|UBYHOST_META_' go/cmd go/internal/scheduler go/internal/jobs deploy/lightsail/docker-compose.yml`: matches only in `go/internal/jobs/queue_test.go` (lines 65, 72, 74, 286). The compose file and `register_*` files have no matches.

`python3 scripts/context_lint.py`: `context lint: OK` (last lines: the WARN list, `next free: task 2187 | goose migration 00055`, `context lint: OK`).

`gofmt -l` on the changed Go packages: no output.

## 3. Section 7 ticks

- [x] `"meta_capi"` no-op handler, interval, and `jobNames` label removed; `go build ./cmd/ubyhost-web` succeeds.
- [ ] All 3 Go test packages pass. `internal/jobs` fails (see Deviations).
- [x] All 4 `UBYHOST_META_*` lines removed from `deploy/lightsail/docker-compose.yml`.
- [x] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 4. Deviations

Done: steps 1 to 5. Left: step 6 (tests pass), blocked.

Blocker (brief §8, file outside §3): `go/internal/jobs/queue_test.go` `TestJobNamesCoverAllKinds` (around line 286) still expects `meta_capi` in `jobNames`. It fails after the §4 step 4 edit. `queue_test.go` is not in brief §3, so I did not edit it. Lines 65, 72 and 74 also use `meta_capi` as a test literal.

## 5. Questions

- Should `go/internal/jobs/queue_test.go` be added to brief §3? The fix is to drop `"meta_capi"` from the kinds list at line 286 and update the expected count (15 to 14). Alternatively, the brief could keep the `jobNames` label until the test is updated.

## 6. Owner steps left

1. Confirm `meta_capi` is removed from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env`, and that the `UBYHOST_META_*` lines are gone, before merging (brief owner step 1).
2. Keep this PR a draft until the `2180` soak and the `.env` cut are done. Merge only on green via `scripts/merge-pr-on-green.sh`.
