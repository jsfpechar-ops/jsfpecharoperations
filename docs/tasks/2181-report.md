# 2181 report

Status: blocked

## 1. Files changed (git diff --stat vs base)

```
 deploy/lightsail/docker-compose.yml                |  1 -
 go/cmd/ubyhost-web/register_job_mail.go            | 11 -
 go/internal/lifecyclemail/ (9 files)               | deleted
 go/internal/web/public/unsub_test.go               |  9 -
```

Steps 1 to 4 are done and committed as `2181 step 1` to `2181 step 4`. This report is `2181 report`.

## 2. Commands (last lines of output)

1. `cd go && go test ./cmd/ubyhost-web/... ./internal/web/public/... -count=1 2>&1 | tail -30`
   ```
   ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	2.160s
   ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/public	0.168s
   ```
   Result: pass, 0 failures.
2. `cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30`
   Result: exit 0, no error output.
3. `rg -n 'internal/lifecyclemail|UBYHOST_LIFECYCLE_MAIL' go deploy/lightsail/docker-compose.yml`
   Result: 3 matches, all outside §3 (see Deviations). The brief expected no matches.
4. `python3 scripts/context_lint.py 2>&1 | tail -30`
   ```
   WARN  test_signed_in_chrome.py::test_the_support_line_is_not_part_of_the_legal_link_row ... (pre-existing)
   ERROR docs/context/architecture.md: path target missing: go/internal/lifecyclemail/
   next free: task 2187 | goose migration 00055
   context lint: FAIL
   ```

## 3. Section 7 acceptance

- [x] `go/internal/lifecyclemail/` deleted; `go build ./cmd/ubyhost-web` succeeds.
- [x] `go test ./cmd/ubyhost-web/... ./internal/web/public/...` passes, 0 failures.
- [x] Unsubscribe token verification and forgery tests in `unsub_test.go` still pass.
- [x] `UBYHOST_LIFECYCLE_MAIL` removed from `deploy/lightsail/docker-compose.yml`.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`. It reports FAIL (see Deviations).

## 4. Deviations

- Stopped on a §8 condition. Context lint fails because `docs/context/architecture.md` line 28 names `go/internal/lifecyclemail/`. That file is outside §3, so I did not edit it.
  Done: steps 1 to 4. Left: lint fix (remove `` `go/internal/lifecyclemail/`, `` from line 28), then rerun lint.
- Left these references, all outside §3: `go/cmd/ubyhost-web/register_job_mail_test.go:49` (test env key), `go/cmd/ubyhost-web/completion_hooks_db_test.go:60` (`t.Setenv`), and the comment in `go/internal/web/public/unsub_token.go:6`. None affects build or tests. The brief's §6 "no matches" expectation is wrong for these.
- `TestUnsubTokenFromGo` keeps its name and its doc comment. The comment still says the Go job writes the token, which is now false. I did not rename or reword it.
- Step 2 check: `register_job_mail_test.go` has no assertion on a `lifecycle` step, so no §8 stop from that check.
- Base: brief says `ce0437133`. Branch HEAD was `b757bcc3f`, which descends from it.

## 5. Questions

- Approve the extra one-line edits above (architecture doc, plus optional comment and test-key cleanups), or should the lint rule be changed instead?
- Brief says ship after 2183. I did not verify that 2183 is merged.

## 6. Owner steps left

1. Approve the architecture doc fix, then the executor (or you) removes the `go/internal/lifecyclemail/` entry and reruns `python3 scripts/context_lint.py`.
2. Confirm 2183 is merged and staging deploy is green.
3. Merge the PR on green with `scripts/merge-pr-on-green.sh`. Keep it a draft until lint is OK.
