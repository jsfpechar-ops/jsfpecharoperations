# 2138 report: Multi-channel Calendar and ARI editor

Status: review. Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Not pushed.

## Files changed

- `static/pms-calendar.css` (121 lines): tokens only, desktop timeline at 1024px+, right-side ARI panel, 390px vertical month list, compliance dot classes.
- `go/internal/web/pmscal/i18n.json`: CS and EN, 100% key parity, no dashes.
- `go/internal/web/pmscal/templates/calendar.tmpl` (92 lines): one Save, sync badge `Queued` or `Synced`.
- `go/internal/web/pmscal/store.go` (182): `CalendarStore`, `PGStore`. Every query filters `owner_user_id`. `SaveARIRange` writes days and outbox rows in one transaction.
- `go/internal/web/pmscal/plan.go` (157): pure planner. Availability and restrictions go to separate rows. Restriction pointers are set only for changed fields.
- `go/internal/web/pmscal/handlers.go` (174), `page.go` (64), `form.go` (55), `deps.go` (139).
- `go/cmd/ubyhost-web/register_web_pmscal.go` (24): mounts `GET /calendar` and `POST /calendar/ari`.
- `go/internal/web/pmscal/calendar_fakes_test.go` (124), `calendar_test.go` (221).

## Command tails

- `go test -race -count=1 ./internal/web/pmscal/... ./cmd/ubyhost-web/...`: `ok` for both packages.
- `go vet ./internal/web/pmscal/... ./cmd/ubyhost-web/...`: clean.
- `gofmt -l`: clean.
- `python3 scripts/context_lint.py`: `context lint: OK`. The WARN lines were already there before this change.

## Section 7 acceptance

- [x] Cross-tenant 404 (GET and POST), non-Ultra 404 (`standard`, `max`), CSRF 403: tested.
- [x] Past date, reversed range, and over-365-day range rejected with a 400 and a localized field key: tested. A 365-day range is accepted.
- [x] Price-only edit (2000 to 2400 CZK) emits one `restrictions` row with `rate = 240000` and every other pointer nil. No availability row: tested.
- [x] Block-dates edit emits one `availability` row with `availability = 0` and no restrictions row: tested.
- [x] Zero inline styles, zero raw hex, CS/EN parity, zero dashes, race clean: tested.

## Deviations

- Booking bars and UbyPort compliance dots are not rendered. The reservation schema was not read in this session, so the timeline shows day cells only. The CSS classes exist.
- The brief's `var(--acc)` is not defined in `static/tokens.css`. The CSS uses `var(--accent)`.
- The CSS is linked from the template, not from the layout head.
- The 390, 768 and 1280 browser layout lint and screenshots (AGENTS.md rule 10) were not run. The page is not linked from the sidebar yet.
- Weekday names are not localized. The day cells show the day number only.
- Nothing was pushed.
