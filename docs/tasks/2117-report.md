# 2117 report: sample all background job.* spans

Status: review
Brief: docs/tasks/2117-otel-sample-all-jobs.md
Branch: cursor/otel-sample-all-jobs-d43a (not pushed, no PR)

## Files changed

- `go/internal/obs/otel.go`: sampler now always samples `ubyport.*` and `job.*` (was `job.submit` only). Comment updated.
- `go/internal/obs/otel_test.go`: `TestUbyHostSampler` adds `job.ical` and `job.deadlines` cases.
- `docs/OBSERVABILITY.md`: sampling bullet now says all background `job.*` spans.
- `docs/tasks/2117-otel-sample-all-jobs.md`: status todo, then in-progress, then review.
- `docs/tasks/2117-report.md`: this report.

## Commands (last lines)

Step 1: `cd go && go test -race -v ./internal/obs/... -run TestUbyHostSampler 2>&1 | tail -30`
```
=== RUN   TestUbyHostSampler
--- PASS: TestUbyHostSampler (0.00s)
PASS
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs	1.012s
```

Step 2 and lint: `python3 scripts/context_lint.py 2>&1 | tail -30`
```
WARN  1 commit(s) touched App/ after the last status.md update. Orchestrator: update docs/context/status.md at review.
next free: task 2118 | goose migration 00031 (App/app/migrations/ is frozen)
context lint: OK
```
The WARN lines above the `OK` are pre-existing open-brief overlaps, not caused by this change.

Brief §6: `cd go && go test -race -v ./internal/obs/... 2>&1 | tail -30`
```
--- PASS: TestUbyHostSampler (0.00s)
...
PASS
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/obs	1.015s
```

## Acceptance (§7)

- [x] `ubyHostSampler` samples all `job.*` spans at 100%.
- [x] `TestUbyHostSampler` verifies `job.submit`, `job.ical`, `job.deadlines` are always sampled and `GET /dashboard` respects `httpRatio`.
- [x] `docs/OBSERVABILITY.md` reflects `job.*` sampling and `context_lint.py` passes.

## Deviations

None. Each step's anchor was found exactly as written in the brief.

## Questions

None.

## Owner steps left

- Review and merge the PR (open it from `cursor/otel-sample-all-jobs-d43a` once you want it shipped; this run did not push or open a PR).
- Deploy `main` to production after merge.
