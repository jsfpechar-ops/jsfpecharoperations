# 2180: Archive Meta CAPI Phase A — unschedule `meta_capi`, keep no-op drain handler

Status: todo
Depends on: 2181 | Base commit: ce0437133 | Branch: task/2180-archive-meta-capi
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Stop scheduling `meta_capi` (1,009 empty runs/week) and delete `go/internal/metacapi/` while keeping a **no-op drain handler** in `register_jobs.go` (`drainedJobKinds`) as Wave 1 Step 2A of [go-simplification-jan2027](../plans/go-simplification-jan2027.md). This makes the release **100% reversible with zero `.env` changes**: the previous image still boots on the unchanged `.env` if rolled back, while any pending/leased `meta_capi` rows in `job` drain cleanly to `done_at`. Follow-up brief `2185` removes the no-op handler and `UBYHOST_META_*` compose vars after `.env` is updated.

## 2. Context

- Owner decision (2026-12-30, revised 2027-01-02): retire Meta CAPI in two reversible releases; keep PostHog and keep `ad_click` (still used by `go/internal/signup/register.go` and `go/internal/signup/export.go`).
- Why two steps: `go/cmd/ubyhost-web/job_config.go` rejects unknown kinds in `UBYHOST_JOB_QUEUE_KINDS`, whereas the previous binary's `scheduler.Setup` rejects an `.env` missing `meta_capi`, and `scripts/rollback-prod.sh` sources the live `.env`. Keeping a no-op `"meta_capi"` handler in `register_jobs.go` lets this binary boot cleanly **both** with `meta_capi` in `.env` (old `.env`) and without it (new `.env`).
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
  		"meta_capi": func(ctx context.Context) (int, error) {
  			sum, err := metacapi.Send(ctx, pool, metacapi.ConfigFromEnv(os.LookupEnv), nil, time.Now())
  			if sum != (metacapi.Summary{}) {
  				slog.Info("meta conversions", "sent", sum.Sent, "retry", sum.Retry, "failed", sum.Failed, "expired", sum.Expired)
  			}
  			return sum.Sent, err
  		},
  ```
- `go/cmd/ubyhost-web/register_scheduler_test.go` lines 97-107:
  ```go
  	for kind := range goHandlers(nil) {
  		m, ok := every[kind]
  		if !ok {
  			t.Errorf("%s runs in Go but is not scheduled", kind)
  			continue
  		}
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
- `go/internal/web/customers/ops.go` line 46 & `ops_test.go` line 127 & `go/internal/web/auth/opspage/data.go` line 144: remove `meta_capi` so `/admin` and `/admin/operations` do not report the unscheduled job as Late.
- `go/internal/web/auth/opspage/testdata/admin_operations_golden.json` has 5 cases (`en`/`cs`/`vi` `full`, `en`/`cs` `users`) where `Meta conversion sending` / `Odesílání konverzí do mety` / `Gửi chuyển đổi meta` is rendered as a 10-line `Late` table row and counted in both `href=#ops-jobs` (`<strong class=ops-health-count>`) and `id=ops-jobs-help` (`<span class=ui-badge ui-badge-action>`). Updating that golden fixture here prevents a CI `go-test` failure when `UBYHOST_TEST_DATABASE_URL` runs `TestPageMatchesPython`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/metacapi/` | delete | Remove entire package (`send.go`, `send_test.go`, and any fixtures in that directory) |
| `go/cmd/ubyhost-web/register_jobs.go` | edit | Remove `metacapi` import; add `drainedJobKinds = map[string]bool{"meta_capi": true}`; keep `"meta_capi": 10` in `jobIntervals` and replace `"meta_capi"` handler with a no-op drain handler `func(context.Context) (int, error) { return 0, nil }` |
| `go/cmd/ubyhost-web/register_scheduler_test.go` | edit | In `TestSchedulerCoversEveryGoKind`, skip `if drainedJobKinds[kind] { continue }` |
| `go/cmd/ubyhost-web/job_config_test.go` | edit | Add `TestValidateJobConfigDrainedMetaCapi` proving `validateJobConfig` succeeds both with `meta_capi` in `UBYHOST_GO_JOB_KINDS`/`UBYHOST_JOB_QUEUE_KINDS` and without it |
| `go/internal/scheduler/scheduler.go` | edit | Remove `{Kind: "meta_capi", Every: 10 * m},` from `Plan` |
| `go/internal/scheduler/scheduler_test.go` | edit | Update interval count `10` → `9`, remove `meta_capi,` from `all`, and update `len(plan) != 15` → `14` |
| `go/internal/web/customers/ops.go` | edit | Remove `"meta_capi": 10,` from `jobIntervals` |
| `go/internal/web/customers/ops_test.go` | edit | Remove `, "meta_capi"` from the fresh-jobs seed slice |
| `go/internal/web/auth/opspage/data.go` | edit | Remove `{"meta_capi", 10}, ` from `jobIntervals` |
| `go/internal/web/auth/opspage/testdata/admin_operations_golden.json` | edit | Remove the 10-line `meta_capi` `<tr>` row in all 5 cases and decrement both job-problem counters by 1 (`"10"` → `"9"` in the 3 `full` cases, `"14"` → `"13"` in the 2 `users` cases) |

No other file may change.

## 4. Steps

1. Delete `go/internal/metacapi/` (`git rm -r go/internal/metacapi`).
2. Edit `go/cmd/ubyhost-web/register_jobs.go`:
   - Remove `"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/metacapi"`.
   - Near `paymentJobKinds`, add:
     ```go
     // drainedJobKinds are unscheduled jobs kept as no-op handlers for one release so
     // existing .env files stay rollback-compatible while queued rows drain to done_at.
     var drainedJobKinds = map[string]bool{"meta_capi": true}
     ```
   - Keep `"meta_capi": 10` in `jobIntervals`.
   - Replace the `"meta_capi"` handler body with:
     ```go
     		"meta_capi": func(context.Context) (int, error) {
     			return 0, nil
     		},
     ```
3. Edit `go/cmd/ubyhost-web/register_scheduler_test.go`:
   - In `TestSchedulerCoversEveryGoKind`, add `if drainedJobKinds[kind] { continue }` at the top of `for kind := range goHandlers(nil)`.
   - Keep `allQueued` unchanged (still includes `meta_capi` during Phase A).
4. Edit `go/cmd/ubyhost-web/job_config_test.go`:
   - Add `TestValidateJobConfigDrainedMetaCapi` testing `validateJobConfig` succeeds with `UBYHOST_SCHEDULER=go` for **both** `allQueued` (old `.env`) and `strings.Replace(allQueued, ",meta_capi", "", 1)` (new `.env`).
5. Edit `go/internal/scheduler/scheduler.go` and `go/internal/scheduler/scheduler_test.go`:
   - Remove `{Kind: "meta_capi", Every: 10 * m},` from `Plan`.
   - Update `TestCoalesceAfterAStall` (`len(got) != 9`) and `TestSetupNeedsEveryKindQueued` (remove `meta_capi,` from `all`, change `len(plan) != 15` to `14`).
6. Edit `go/internal/web/customers/ops.go`, `go/internal/web/customers/ops_test.go`, and `go/internal/web/auth/opspage/data.go` to remove `meta_capi`.
7. Update `go/internal/web/auth/opspage/testdata/admin_operations_golden.json` deterministically with Python so all 5 cases remove the 10-line `meta_capi` row and decrement both job-problem counts by 1:
   ```bash
   python3 - <<'PY'
   import json
   p = "go/internal/web/auth/opspage/testdata/admin_operations_golden.json"
   with open(p) as f:
       data = json.load(f)
   labels = {"Meta conversion sending", "Odesílání konverzí do mety", "Gửi chuyển đổi meta"}
   for c in data["cases"]:
       lines = c["lines"]
       idx = next(i for i, l in enumerate(lines) if l in labels)
       assert lines[idx - 2] == "<tr class=ui-row>" and lines[idx + 8] == "<tr class=ui-row>"
       del lines[idx - 2 : idx + 8]
       for anchor, offset in (("<a class=ops-health-tile ops-health-tile-danger href=#ops-jobs>", 2), ("<span class=help-tip-body id=ops-jobs-help>", 4)):
           ai = lines.index(anchor)
           lines[ai + offset] = str(int(lines[ai + offset]) - 1)
   with open(p, "w") as f:
       json.dump(data, f, indent=1, ensure_ascii=False)
       f.write("\n")
   PY
   ```
   Check `git diff --stat go/internal/web/auth/opspage/testdata/admin_operations_golden.json` — it should touch ~60 lines (5 cases × 10 deleted row lines + 5 × 2 count decrements).
8. Run §6 commands and commit cleanly.

## 5. Do not touch

- `go/internal/ubyport/` (UbyPort filing — Rule 1)
- `go/internal/posthog/` (PostHog stays kept)
- `go/internal/signup/` and `go/internal/retention/` (`ad_click` stays live)
- `go/internal/jobs/queue.go` and `deploy/lightsail/docker-compose.yml` (cleaned up in Phase B `2185`)
- `go/internal/web/public/` and `migrations_pg/`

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
rg -n 'internal/metacapi' go 2>&1 | tail -30
```
Expected: no matches.

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] `go/internal/metacapi/` deleted and `go build ./cmd/ubyhost-web` succeeds.
- [ ] `meta_capi` is no longer in `scheduler.Plan`, `customers/ops.go`, or `opspage/data.go`, and `admin_operations_golden.json` is updated across all 5 cases.
- [ ] No-op `"meta_capi"` drain handler remains in `register_jobs.go` (`drainedJobKinds`), and `TestValidateJobConfigDrainedMetaCapi` proves startup passes both with and without `meta_capi` in `.env`.
- [ ] All 5 Go test packages in §6 pass with 0 failures.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt or golden-JSON assertion fails;
- a test fails twice;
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
- `go/internal/web/auth/opspage/testdata/admin_operations_golden.json`

## Owner steps

1. Merge PR on green via `scripts/merge-pr-on-green.sh` (confirm CI `go` shard 2 runs `opspage` `TestPageMatchesPython` green against Postgres 17).
2. Deploy to staging, verify rollback works with **unchanged `.env`**, then deploy to production with **unchanged `.env`**.
3. After soak, confirm 0 open `meta_capi` rows remain (`SELECT count(*) FROM job WHERE kind='meta_capi' AND done_at IS NULL AND dead_at IS NULL`), then remove `meta_capi` from `UBYHOST_GO_JOB_KINDS` and `UBYHOST_JOB_QUEUE_KINDS` in staging and production `.env` before running Phase B (`2185`).
