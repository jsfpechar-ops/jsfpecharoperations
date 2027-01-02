---
cursor:
  subagentId: "bc-11a2e259-a148-5aaf-927c-a5da8b06831d"
---
# 2182 report: Archive Web Push Phase A

Status: review

## 1. Files changed

Branch head after this report: `git diff --stat origin/main` covers the brief's files. The step 7 test update and the two blockers from the previous run were resolved by commit `40343edea` ("2182 step 7 and CI fixes"), which also regenerated `go/internal/scheduler/testdata/python_schedule.json` without `push` and fixed the `pushsend` line in `docs/context/architecture.md`. That commit is not mine; this run did not edit those two files. My commit on top only replaces the earlier blocked report.

```
docs/context/architecture.md                       |   2 +-
go/internal/scheduler/testdata/python_schedule.json | 762 -----
go/internal/web/settings/security_phone_test.go    |  83 +--
```

## 2. Commands (this run, local PostgreSQL 16 on port 55432)

- `go test ./cmd/ubyhost-web/... ./internal/scheduler/... ./internal/jobs/... ./internal/web/customers/... ./internal/web/auth/opspage/... ./internal/web/settings/... -count=1`: `ok` for all 6 packages.
- `go build ./cmd/ubyhost-web`: exit 0, no output.
- `rg -n 'internal/(pushweb|pushsend|webpush)' go`: one match, the comment at `go/internal/web/stayfees/actions_test.go:95` (harmless per the brief).
- `python3 scripts/context_lint.py`: `context lint: OK`.

## 3. §7 acceptance

- [x] `pushweb`, `pushsend`, `webpush` deleted; `go build ./cmd/ubyhost-web` succeeds
- [x] `"push"` removed from `scheduler.Plan`, `ops.go`, `opspage/data.go` and the golden JSON; `/account/push/*` routes removed
- [x] no-op `"push"` drain handler kept; `TestValidateJobConfigDrainedPush` added
- [x] `/settings/phone` renders `#settings-install` and never `#settings-alerts`
- [x] `docker-compose.yml` sets `UBYHOST_WEB_PUSH: "0"`
- [x] all 6 Go packages pass; `context_lint.py` reports OK

## 4. Deviations

- VAPID keys live in the settings table (`web_push_vapid_private`), not env vars, so the retired-push test varies only `UBYHOST_WEB_PUSH`.
- No template edit was needed: `group_phone.tmpl` gates `#settings-alerts` on `.PushAvailable`, which `loadPhone` leaves false.

## 5. Owner steps left

Unchanged from the brief. Keep `UBYHOST_WEB_PUSH=0` in `.env`, do not change job kinds, and hold `2186` until soak and the `.env` cut. PR #1937 is still a draft; moving it to ready is pending.
