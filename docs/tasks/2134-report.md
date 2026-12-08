# 2134 report

Status: blocked
Branch: cursor/pms-whitelabel-nextpax-plan-074c (not pushed)

## Done

- Step 1: `go/internal/web/pmsweb/i18n.json` (commit `8740bab70`). 23 CS keys, 23 EN keys, parity OK, no em dashes.
- Step 2: `go/internal/web/pmsweb/templates/channels.tmpl` (commit `37a652e01`). 16 `t` keys used, all present in both languages. No `<style>`, no `style=`, no raw hex, no em dashes.

## Not done (left for next session)

- Step 3: `channels.go` (handlers, guards, `ChannelsDeps` with `ChannelStore`, `BillingResolver`, `SessionResolver`, `FeedSyncer`) and `go/cmd/ubyhost-web/register_web_pms_channels.go`.
- Step 4: `channels_test.go`.
- Step 5: `go/internal/pms/certification_test.go`.
- Step 6: §6 commands. Not run. No Go files exist yet under `pmsweb`, so they would fail or be meaningless.

## Files changed

- `go/internal/web/pmsweb/i18n.json` (new)
- `go/internal/web/pmsweb/templates/channels.tmpl` (new)
- `docs/tasks/2134-channel-iframe-and-certification-tests.md` (status line only)
- `docs/tasks/2134-report.md` (new)

## Deviations

- Base URL env var: brief says `CHANNEX_APP_URL`; the code uses `CHANNEX_BASE_URL` (`go/cmd/ubyhost-web/register_pms.go`). Used the real one.
- Template classes: brief names `ui-page-narrow`, `ui-section-card`, `ui-kv`, `ui-kv-row`. Not verified in the repo, so the template uses only classes already in `webhooks_settings.tmpl` (`ui-section`, `ui-sub`, `ui-card`, `ui-dl`, `ui-actions`, `ui-btn-*`).
- iFrame `sandbox` value (`allow-scripts allow-forms allow-popups allow-same-origin`) is a guess. It has not been checked against live Channex and needs a review.
- `design-system.md` and the plan were not read, because the user limited reads to the listed files.
- Test package: `certification_test.go` must be `package pms_test` to import `pms/channex` (import cycle otherwise). That means it cannot reuse the unexported fakes in `ari_worker_test.go` and `booking_webhook_test.go`. Write its own small queue fake.

## Questions

- None blocking. Next session should confirm the `session.Host` field names (`Workspace.ID`, `User.Email`) and the apartment owner lookup before writing `channels.go`.

## Owner steps left

- None yet.

## Checks

- Commands in brief §6 were not run (see Not done, step 6).
- Lint not run.
