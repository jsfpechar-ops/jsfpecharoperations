# 2182 report: Archive Web Push Phase A

Status: blocked

## 1. Files changed

- Deleted (git rm): `go/internal/pushweb/`, `go/internal/pushsend/`, `go/internal/webpush/`
- Edited: `go/cmd/ubyhost-web/register_jobs.go`, `register_web.go`, `register_scheduler_test.go`, `job_config_test.go`, `register_web_settings_security_test.go`
- Edited: `go/internal/scheduler/scheduler.go`, `scheduler_test.go`
- Edited: `go/internal/web/customers/ops.go`, `ops_test.go`, `go/internal/web/auth/opspage/data.go`, `testdata/admin_operations_golden.json` (5 cases, brief script with asserts)
- Edited: `go/internal/web/settings/phone.go`
- Edited: `deploy/lightsail/docker-compose.yml` (`UBYHOST_WEB_PUSH: "0"`)
- Added: `TestValidateJobConfigDrainedPush` in `job_config_test.go`
- Not edited yet: `go/internal/web/settings/security_phone_test.go`

## 2. Commands (last lines)

- `gofmt -l` on the changed packages: no output (clean).
- `cd go && go build ./cmd/ubyhost-web`: exit 0, no output.
- `go vet ./cmd/ubyhost-web ./internal/scheduler ./internal/web/settings ./internal/web/customers ./internal/web/auth/opspage`:
  `vet: internal/web/settings/security_phone_test.go:350:10: undefined: webPushOn`
- Golden script: `golden ok 5`.
- §6 `go test` and `context_lint.py`: not run (blocked at the tool-call cap).

## 3. §7 ticked

- [x] pushweb, pushsend, webpush deleted; `go build ./cmd/ubyhost-web` succeeds
- [x] `"push"` removed from `scheduler.Plan`, `ops.go`, `opspage/data.go`, golden JSON; `/account/push/*` routes removed
- [x] no-op `"push"` drain handler kept (`drainedJobKinds`); `TestValidateJobConfigDrainedPush` added (not run)
- [ ] `/settings/phone` test assertions (security_phone_test.go not yet updated)
- [x] `docker-compose.yml` sets `UBYHOST_WEB_PUSH: "0"`
- [ ] 6 Go test packages pass; context lint not run

## 4. Deviations

- Done: steps 1 to 6 and 8. Left: step 7 (`security_phone_test.go`) and the §6 test and lint run.
- `security_phone_test.go` line 350 still calls `webPushOn`, so the `internal/web/settings` test package does not compile. Its push-row tests (`TestSettingsPhone`, `TestSettingsPhonePushOff`, the device-list tests) also still expect push markup.
- `phone.go`: header comment and `loadPhone` doc comment reworded because they described the removed push row. `PushDevice`, `PhoneData` fields kept because the template reads them.
- PR opened as draft, not ready, because the branch is not green.

## 5. Questions

- For the next session: should the `security_phone_test.go` push-on tests become push-off assertions (as the brief's step 7 reads), or be deleted?

## 6. Owner steps left

- None before the PR is ready. After merge, the brief's owner steps apply (keep `UBYHOST_WEB_PUSH=0` in `.env`, do not change job kinds, `2186` waits for soak).
