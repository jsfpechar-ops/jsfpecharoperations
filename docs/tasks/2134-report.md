# 2134 report

Status: blocked
Branch: cursor/pms-whitelabel-nextpax-plan-074c (not pushed)

## Done

- Step 1 and 2 (earlier commits): `i18n.json`, `templates/channels.tmpl`.
- Step 3: `go/internal/web/pmsweb/channels.go` (handlers, 185 lines), `channels_deps.go` (embeds, `ChannelsDeps`, narrow interfaces, PG defaults, 163 lines), `go/cmd/ubyhost-web/register_web_pms_channels.go` (48 lines, 3 routes via `registerRoutes`).
- Tests: `channels_test.go` (123), `channels_fakes_test.go` (158), `channels_copy_test.go` (78). Covers cross-tenant 404 (GET, connect, sync), standard/max 404, CSRF 403 with no provider or feed call, connect provisioning + iFrame origin/query + CSP `frame-src`, idempotent re-connect, sync trigger, origin parsing, CS/EN key parity, no em dash, no `<style>`/`style=`/hex, template keys exist.

## Not done

- Step 4: `go/internal/pms/certification_test.go` (4 Channex certification scenarios). Not written. It needs the ARI and booking wire shapes from `internal/pms/channex/ari.go` and `bookings.go`, which were not read this session.
- Step 5: not run against the full scope (the commands below were run on the existing files only).

## Files changed

- `go/internal/web/pmsweb/channels.go` (new)
- `go/internal/web/pmsweb/channels_deps.go` (new)
- `go/internal/web/pmsweb/channels_test.go`, `channels_fakes_test.go`, `channels_copy_test.go` (new)
- `go/cmd/ubyhost-web/register_web_pms_channels.go` (new)
- `docs/tasks/2134-report.md`

## Checks

- `GOTOOLCHAIN=auto go test -race -count=1 ./internal/web/pmsweb/... ./internal/pms/... ./cmd/ubyhost-web/...` (exit 0):
  - `ok  .../internal/web/pmsweb  1.037s`
  - `ok  .../internal/pms  1.056s`
  - `ok  .../internal/pms/channex  1.038s`
  - `ok  .../cmd/ubyhost-web  3.989s`
- `go vet` on the same packages: exit 0.
- `gofmt -l`: no output.
- `python3 scripts/context_lint.py`: `context lint: OK` (WARN lines are pre-existing and unrelated).

## Deviations

- Brief said `channels.go` is one file. It is split into `channels.go` and `channels_deps.go` to stay under 250 lines. Tests are split the same way.
- Ownership: apartment lookup and provisioning use `h.Workspace.ID`, as instructed. The brief text said `owner_user_id = host.OwnerUserID`. Owner should confirm `Workspace.ID` is the owner's user id.
- Apartment defaults used for Channex provisioning are guesses, not read from the schema: currency `CZK`, timezone `Europe/Prague`, max adults `4`. Needs an owner or product decision.
- Base URL env var is `CHANNEX_BASE_URL` (as in `register_pms.go`), not `CHANNEX_APP_URL`.
- `LastSync` is shown only on the sync response, because nothing persists it yet. On a later GET it shows "not run yet".
- Sync calls `PollUnackedFeed`, which is global, not per apartment. It uses a second `BookingIngestor` instance, separate from the worker's. Concurrency is not reviewed.
- Layout: `Nav: "apartments"`, `BodyKind: "detail"`. Not checked against `design-system.md` or the visual screenshots. No 390/768/1280 screenshots taken (no UI test run).
- iFrame `sandbox` value in `channels.tmpl` is a guess and was not verified against live Channex.
- The global CSP in `cmd/ubyhost-web/main.go` allows only `challenges.cloudflare.com` in `frame-src`. The handler sets its own `frame-src` on channels responses. This assumes the security-header middleware runs before the handler, and that assumption is not yet covered by a test.

## Questions

- Confirm the owner id: `h.Workspace.ID` vs `owner_user_id`.
- Confirm currency, timezone, and max adults for the Channex property.

## Owner steps left

- None yet. Step 4 must be done in the next session before merge.
