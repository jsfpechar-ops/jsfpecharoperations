# 2181: Archive Lifecycle Mail (`lifecyclemail` package and mail-job step)

Status: todo
Depends on: 2183 | Base commit: ce0437133 | Branch: task/2181-archive-lifecyclemail
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Remove the unused onboarding lifecycle-mail package (`go/internal/lifecyclemail`), its `"lifecycle"` step in the Go mail job, and `UBYHOST_LIFECYCLE_MAIL` from compose as Wave 1 Step 1 of [go-simplification-jan2027](../plans/go-simplification-jan2027.md). This cut requires **no `.env` job-kind changes**, rolls back cleanly with zero configuration lock-in, and preserves all existing `/mail/unsubscribe/{token}` links in `go/internal/web/public`.

## 2. Context

- Production audit (2026-12-30): `UBYHOST_LIFECYCLE_MAIL=0` and `lifecycle_mail_sent` has `0 rows, 0 writes`.
- `go/internal/lifecyclemail` is imported in only two places: `go/cmd/ubyhost-web/register_job_mail.go` and one test (`TestUnsubTokenFromGo`) in `go/internal/web/public/unsub_test.go`.
- `go/internal/web/public/unsub_token.go` verifies existing signed unsubscribe tokens independently without importing `lifecyclemail`, so old links in sent emails stay valid.
- `go/cmd/ubyhost-web/register_job_mail.go` lines 20-25 and 103-112:
  ```go
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/appconfig"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/lifecyclemail"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailjob"
  ```
  ```go
  	step("lifecycle", func() (map[string]int, error) {
  		// RunDaily holds the once-a-day gate (UBYHOST_LIFECYCLE_MAIL, mail on,
  		// 09:00 Europe/Prague), as Python's run_daily does.
  		summary, err := lifecyclemail.RunDaily(ctx, pool, lifecyclemail.ConfigFromEnv(getenv), now)
  		out := make(map[string]int, len(summary))
  		for k, v := range summary {
  			out["lifecycle_"+k] = v
  		}
  		return out, err
  	})
  ```
- `go/internal/web/public/unsub_test.go` lines 20-25 and 382-399:
  ```go
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/lifecyclemail"
  ```
  ```go
  // TestUnsubTokenFromGo: a token the Go mail job writes is read back, and
  // every forgery fails.
  func TestUnsubTokenFromGo(t *testing.T) {
  	f := loadUnsub(t)
  	tok, err := lifecyclemail.UnsubscribeToken(f.Secret, 7, f.Address)
  	if err != nil {
  		t.Fatal(err)
  	}
  	id, digest, ok := readUnsubscribeToken(f.Secret, tok)
  	if !ok || id != 7 || digest != lifecyclemail.EmailHash(f.Secret, f.Address) {
  		t.Fatalf("Go token read as %d %q %v", id, digest, ok)
  	}
  	if id, digest, ok := readUnsubscribeToken(f.Secret, f.Tokens["host_no_address"]); !ok || id != 1 || digest != "" {
  		t.Fatalf("token without address read as %d %q %v", id, digest, ok)
  	}
  	if id, _, ok := readUnsubscribeToken(f.Secret, f.Tokens["host"]); !ok || id != 1 {
  		t.Fatal("Python token not read")
  	}
  ```
- `deploy/lightsail/docker-compose.yml` line 153:
  ```yaml
        UBYHOST_LIFECYCLE_MAIL:
  ```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/lifecyclemail/` | delete | Remove entire package |
| `go/cmd/ubyhost-web/register_job_mail.go` | edit | Remove `lifecyclemail` import and the `step("lifecycle", ...)` block |
| `go/internal/web/public/unsub_test.go` | edit | Remove `lifecyclemail` import and the 7-line `lifecyclemail.UnsubscribeToken` sub-check in `TestUnsubTokenFromGo` (keep all `f.Tokens[...]` valid & forgery checks intact!) |
| `deploy/lightsail/docker-compose.yml` | edit | Remove `UBYHOST_LIFECYCLE_MAIL:` line from `ubyhost-go.environment` |

No other file may change.

## 4. Steps

1. Delete `go/internal/lifecyclemail/` (`git rm -r go/internal/lifecyclemail`).
   Run: `git status --short go/internal/lifecyclemail | tail -30`
   Expected: deleted files under `go/internal/lifecyclemail/`.
2. Edit `go/cmd/ubyhost-web/register_job_mail.go`:
   - Remove `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/lifecyclemail"`.
   - Remove the `step("lifecycle", func() (map[string]int, error) { ... })` block.
   - Check `go/cmd/ubyhost-web/register_job_mail_test.go` (if any test asserts `"lifecycle"` step counts, STOP §8 and report rather than touching files outside §3).
3. Edit `go/internal/web/public/unsub_test.go`:
   - Remove `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/lifecyclemail"`.
   - In `TestUnsubTokenFromGo`, remove the `tok, err := lifecyclemail.UnsubscribeToken(...)` through `if !ok || id != 7 || ...` lines while keeping every `f.Tokens[...]` valid-token and forgery assertion intact.
4. Edit `deploy/lightsail/docker-compose.yml`: remove the `UBYHOST_LIFECYCLE_MAIL:` line.
5. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/internal/mail/` and `go/internal/mailjob/` (transactional SES mail, guest reminders, and stay-fee mail stay untouched)
- `go/internal/web/public/unsub_token.go` and `unsub_store.go` (existing unsubscribe links stay working)
- `go/internal/retention/workspace_delete.go` and `migrations_pg/` (`lifecycle_mail_sent` table is not dropped in Wave 1)

## 6. Commands

```bash
cd go && go test ./cmd/ubyhost-web/... ./internal/web/public/... -count=1 2>&1 | tail -30
```
Expected: `ok` for both packages, 0 failures.

```bash
cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30
```
Expected: exit 0, no output.

```bash
rg -n 'internal/lifecyclemail|UBYHOST_LIFECYCLE_MAIL' go deploy/lightsail/docker-compose.yml 2>&1 | tail -30
```
Expected: no matches.

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `go/internal/lifecyclemail/` deleted and `go build ./cmd/ubyhost-web` succeeds.
- [ ] `go test ./cmd/ubyhost-web/... ./internal/web/public/...` passes with 0 failures.
- [ ] Existing unsubscribe token verification & forgery tests in `unsub_test.go` still pass.
- [ ] `UBYHOST_LIFECYCLE_MAIL` removed from `deploy/lightsail/docker-compose.yml`.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice (for example if a mail-job test expects `lifecycle_*` count keys);
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2181-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/register_job_mail.go`
- `go/internal/web/public/unsub_test.go`

## Owner steps

1. Confirm Wave 0 pre-flight is complete (`archive/v1-full-monolith` tag/branch protected, `2183` merged, staging deploy green).
2. Merge PR on green via `scripts/merge-pr-on-green.sh`.
3. Verify automatic staging deploy succeeds and `/mail/unsubscribe/<token>` still renders on staging before deploying to production (no `.env` edit required).
