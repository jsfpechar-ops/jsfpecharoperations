# 2181 report

Status: review

## 1. Files changed (`git diff --stat origin/main...HEAD`)

```
 deploy/lightsail/docker-compose.yml                |   1 -
 docs/context/architecture.md                       |   2 +-
 docs/tasks/2181-report.md                          |  62 ++
 go/cmd/ubyhost-web/completion_hooks_db_test.go     |   1 -
 go/cmd/ubyhost-web/register_job_mail.go            |  11 -
 go/cmd/ubyhost-web/register_job_mail_test.go       |   1 -
 go/internal/lifecyclemail/ (9 files)               | deleted
 go/internal/web/public/unsub_test.go               |  11 +-
 go/internal/web/public/unsub_token.go              |   2 +-
 17 files changed, 65 insertions(+), 3099 deletions(-)
```

Steps 1 to 4 are committed as `2181 step 1` to `2181 step 4`. The follow-up fixes are committed as `2181 follow-up: lint path and leftover lifecyclemail refs`. This report is `2181 report`.

## 2. Commands (last lines of output)

1. `cd go && go test ./cmd/ubyhost-web/... ./internal/web/public/... -count=1 2>&1 | tail -30`
   ```
   ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	2.134s
   ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/public	0.152s
   ```
   Result: pass, 0 failures.
2. `cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30`
   Result: exit 0, no error output. The built binary was removed from the worktree and not committed.
3. `rg -n 'internal/lifecyclemail|UBYHOST_LIFECYCLE_MAIL' go deploy/lightsail/docker-compose.yml | tail -30`
   Result: 0 matches.
4. `python3 scripts/context_lint.py 2>&1 | tail -30`
   ```
   next free: task 2187 | goose migration 00055
   context lint: OK
   ```
   The `WARN` lines above these are pre-existing and do not fail the lint.

## 3. Section 7 acceptance

- [x] `go/internal/lifecyclemail/` deleted; `go build ./cmd/ubyhost-web` succeeds.
- [x] `go test ./cmd/ubyhost-web/... ./internal/web/public/...` passes, 0 failures.
- [x] Unsubscribe token verification and forgery tests in `unsub_test.go` still pass.
- [x] `UBYHOST_LIFECYCLE_MAIL` removed from `deploy/lightsail/docker-compose.yml`.
- [x] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 4. Deviations

- Orchestrator-approved follow-ups, outside the original §3 list:
  - `docs/context/architecture.md` line 28: removed `go/internal/lifecyclemail/`. Lint now passes.
  - Removed the dead `UBYHOST_LIFECYCLE_MAIL` test env key from `go/cmd/ubyhost-web/register_job_mail_test.go` and its `t.Setenv` line from `go/cmd/ubyhost-web/completion_hooks_db_test.go`.
  - `go/internal/web/public/unsub_token.go`: reworded the comment so it no longer names `internal/lifecyclemail`.
  - `go/internal/web/public/unsub_test.go`: reworded the doc comment on `TestUnsubTokenFromGo`. The test name and all assertions are unchanged.
- The diffstat is taken against `origin/main` (merge-base `b757bcc3f`). The brief's base `ce0437133` is older than main's tip, so a diff against it shows other briefs' files and is not the PR's diff.
- Done: all steps, including the approved follow-ups. Left: nothing in this brief.

## 5. Questions

None.

## 6. Owner steps left

1. Confirm 2183 is merged and the staging deploy is green.
2. Merge PR #1933 on green with `scripts/merge-pr-on-green.sh`. Green merges auto-deploy.
