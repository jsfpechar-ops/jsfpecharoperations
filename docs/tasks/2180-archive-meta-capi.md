# 2180: Archive Meta CAPI (`metacapi` package and `meta_capi` job)

Status: todo
Depends on: none (owner Wave 0 tag `archive/v1-full-monolith` first) | Base commit: da49042f5 | Branch: task/2180-archive-meta-capi
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Remove the unused Meta Conversions API package (`go/internal/metacapi`), its `meta_capi` scheduled background job (1,009 empty runs/week in production), and its compose env vars as Wave 1 of [go-simplification-jan2027](../plans/go-simplification-jan2027.md). PostHog analytics and the `ad_click` database table stay untouched until Wave 4 (`00055`).

## 2. Context

- Owner decision (2026-12-30): archive Meta CAPI out of `main` (preserved in git tag `archive/v1-full-monolith`), keep PostHog.
- Hard rules from `AGENTS.md`: do not touch UbyPort filing (`go/internal/ubyport/`), migrations (`migrations_pg/`), or legal subprocessor copy in `go/internal/web/public/` (subprocessor rows are already gated on `UBYHOST_META_DATASET_ID` + `UBYHOST_META_ACCESS_TOKEN` being set).
- `go/cmd/ubyhost-web/register_jobs.go` lines 20-26, 41-43, 88-94:
  ```go
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ical"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/jobs"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/metacapi"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/payments"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/posthog"
  	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pushsend"
  ```
  ```go
  var jobIntervals = map[string]int{"billing_snapshot": 24 * 60, "stripe_sweep": 24 * 60, "ical": 15, "push": 1, "posthog": 15, "meta_capi": 10, "deadlines": 30}
  ```
  ```go
  		"meta_capi": func(ctx context.Context) (int, error) {
  			sum, err := metacapi.Send(ctx, pool, metacapi.ConfigFromEnv(os.LookupEnv), nil, time.Now())
  			if sum != (metacapi.Summary{}) {
  				slog.Info("meta conversions", "sent", sum.Sent, "retry", sum.Retry, "failed", sum.Failed, "expired", sum.Expired)
  			}
  			return sum.Sent, err
  		},
  ```
- `go/internal/scheduler/scheduler.go` lines 122-125:
  ```go
  		{Kind: "photo_sweep", Every: 12 * 60 * m, FirstAfter: soon},
  		{Kind: "meta_capi", Every: 10 * m},
  		{Kind: "retention", Hour: 3, Minute: 30},
  ```
- `go/internal/scheduler/scheduler_test.go` lines 137-140 and 200-204:
  ```go
  	if len(got) != 10 { // the ten interval kinds; the five cron times are tomorrow
  ```
  ```go
  	all := "ical,submit,deadlines,mail,photo_sweep,meta_capi,retention,stay_fee_mail,stripe_sweep,billing,billing_snapshot,door_codes,posthog,push,guide_import"
  	plan, loc, err := Setup(lookup(map[string]string{"UBYHOST_JOB_QUEUE_KINDS": all}))
  	if err != nil || len(plan) != 15 || loc.String() != Timezone {
  ```
- `go/cmd/ubyhost-web/register_scheduler_test.go` line 11:
  ```go
  const allQueued = "ical,submit,deadlines,mail,photo_sweep,meta_capi,retention,stay_fee_mail,stripe_sweep,billing,billing_snapshot,door_codes,posthog,push,guide_import"
  ```
- `go/internal/jobs/queue.go` line 130:
  ```go
  	"meta_capi":        "Meta conversion sending",
  ```
- `go/internal/web/customers/ops.go` line 46:
  ```go
  		"deadlines": 30, "mail": 5, "photo_sweep": 12 * 60, "meta_capi": 10, "retention": 24 * 60,
  ```
- `go/internal/web/customers/ops_test.go` line 127:
  ```go
  	for _, job := range []string{"submit", "door_codes", "posthog", "push", "guide_import", "stay_fee_mail", "stripe_sweep", "billing_snapshot", "meta_capi"} {
  ```
- `go/internal/web/auth/opspage/data.go` line 144:
  ```go
  		{"deadlines", 30}, {"mail", 5}, {"photo_sweep", 12 * 60}, {"meta_capi", 10}, {"retention", 24 * 60},
  ```
- `deploy/lightsail/docker-compose.yml` lines 247-250:
  ```yaml
        UBYHOST_META_ACCESS_TOKEN:
        UBYHOST_META_DATASET_ID:
        UBYHOST_META_GRAPH_VERSION:
        UBYHOST_META_TEST_EVENT_CODE:
  ```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/metacapi/` | delete | Remove entire package (`send.go`, `send_test.go`, and any fixtures in that directory) |
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `metacapi` import, `"meta_capi": 10` interval, and `"meta_capi"` handler |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | Remove `,meta_capi` from `allQueued` |
| `go/internal/scheduler/scheduler.go` | edit | Remove `{Kind: "meta_capi", Every: 10 * m}` from `Plan` |
| `go/internal/scheduler/scheduler_test.go` | edit | Update interval count `10` → `9`, `all` string (drop `meta_capi,`), and `len(plan) != 15` → `14` |
| `go/internal/jobs/queue.go` | edit | Remove `"meta_capi"` from `jobNames` |
| `go/internal/web/customers/ops.go` | edit | Remove `"meta_capi": 10,` from `jobIntervals` |
| `go/internal/web/customers/ops_test.go` | edit | Remove `"meta_capi"` from the fresh-jobs seed slice |
| `go/internal/web/auth/opspage/data.go` | edit | Remove `{"meta_capi", 10},` from `jobIntervals` |
| `deploy/lightsail/docker-compose.yml` | edit | Remove the 4 `UBYHOST_META_*` lines from `ubyhost-go.environment` |

No other file may change.

## 4. Steps

1. Delete `go/internal/metacapi/` (`git rm -r go/internal/metacapi`).
   Run: `git status --short go/internal/metacapi | tail -30`
   Expected: deleted files under `go/internal/metacapi/`.
2. Edit `go/cmd/ubyhost-web/register_jobs.go`: remove the `metacapi` import line, remove `"meta_capi": 10, ` from `jobIntervals`, and remove the `"meta_capi": func(...) { ... },` map entry.
3. Edit `go/internal/scheduler/scheduler.go`: remove `{Kind: "meta_capi", Every: 10 * m},` from `Plan`.
4. Edit `go/internal/scheduler/scheduler_test.go`:
   - In `TestCoalesceAfterAStall`: change `if len(got) != 10 { // the ten interval kinds; the five cron times are tomorrow` to `if len(got) != 9 { // the nine interval kinds; the five cron times are tomorrow`.
   - In `TestSetupNeedsEveryKindQueued`: remove `meta_capi,` from `all` and change `len(plan) != 15` to `len(plan) != 14`.
5. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`: remove `,meta_capi` from `allQueued`.
6. Edit `go/internal/jobs/queue.go`: remove `"meta_capi":        "Meta conversion sending",` from `jobNames`.
7. Edit `go/internal/web/customers/ops.go` and `go/internal/web/customers/ops_test.go`: remove `"meta_capi": 10,` from `jobIntervals` and remove `, "meta_capi"` from the fresh-jobs seed slice.
8. Edit `go/internal/web/auth/opspage/data.go`: remove `{"meta_capi", 10}, ` from `jobIntervals`.
   - Note: check `go test ./internal/web/auth/opspage/...` right after; if a golden fixture in `opspage/testdata/` fails because it expects a `meta_capi` row, STOP (§8) and report the exact mismatch rather than editing files outside §3.
9. Edit `deploy/lightsail/docker-compose.yml`: remove the 4 `UBYHOST_META_*` lines (`UBYHOST_META_ACCESS_TOKEN`, `UBYHOST_META_DATASET_ID`, `UBYHOST_META_GRAPH_VERSION`, `UBYHOST_META_TEST_EVENT_CODE`).
10. Run the verification commands in §6 and commit cleanly.

## 5. Do not touch

- `go/internal/ubyport/` (UbyPort filing — Rule 1)
- `go/internal/posthog/` (PostHog stays kept)
- `go/internal/web/public/` (legal/subprocessor copy & golden fixtures — leave intact)
- `migrations_pg/` (table `ad_click` is dropped only in Wave 4 / `00055`)
- `go/internal/web/auth/opspage/testdata/` (stop and report if any golden test expects `meta_capi`)

## 6. Commands

```bash
cd go && go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... -count=1 2>&1 | tail -30
```
Expected: `ok` for all 5 packages, 0 failures.

```bash
cd go && go build ./cmd/ubyhost-web 2>&1 | tail -30
```
Expected: exit 0, no output.

```bash
rg -n 'internal/metacapi|"meta_capi"' go/cmd go/internal/scheduler go/internal/jobs go/internal/web/customers go/internal/web/auth/opspage 2>&1 | tail -30
```
Expected: no matches (ignoring `queue_test.go` generic string literals if any remain).

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `go/internal/metacapi/` deleted and `go build ./cmd/ubyhost-web` succeeds.
- [ ] All 5 Go test packages in §6 pass with 0 failures.
- [ ] `meta_capi` is no longer scheduled in `scheduler.Plan`, handled in `register_jobs.go`, or listed in `ops.go` / `opspage/data.go`.
- [ ] The 4 `UBYHOST_META_*` lines are removed from `deploy/lightsail/docker-compose.yml`.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice (especially `opspage` golden fixtures);
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2180-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/register_jobs.go`
- `go/internal/scheduler/scheduler.go`
- `deploy/lightsail/docker-compose.yml`

## Owner steps

1. Verify `archive/v1-full-monolith` tag and branch exist on GitHub before merging this PR.
2. Merge PR on green with `scripts/merge-pr-on-green.sh`.
3. Before deploying on Lightsail, edit `/opt/ubyhost/deploy/lightsail/.env` and remove `meta_capi` from both `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` (and remove any `UBYHOST_META_*` lines).
4. Deploy with `cd /opt/ubyhost/deploy/lightsail && ./scripts/deploy.sh` and verify `/healthz` is `ok`.
