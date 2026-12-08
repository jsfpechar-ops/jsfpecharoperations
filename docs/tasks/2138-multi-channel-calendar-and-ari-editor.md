# 2138: Multi-Channel Calendar & Canonical ARI Editor (`go/internal/web/pmscal/`)

Status: review
Depends on: 2136 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Build the interactive **Multi-Channel Calendar & ARI Editor** (`GET /calendar`, `POST /calendar/ari`) for `Ultra` (`billing.Capabilities.HasARI == true`), matching `docs/design/mockup/ubyhost-ultra-calendar-v1.html` and `docs/design/design-system.md`:
- **Desktop (`1024 px+`):** Multi-property horizontal timeline with booking bars carrying channel icon + UbyPort compliance dot (`green/amber/coral`), open day cells showing nightly price + min-stay, and one right-side `ui-section-card` ARI edit panel (`Open/Block`, `Nightly price` in whole currency converted to minor units at boundary, `Min stay`, `CTA`, `CTD`, `Stop sell`, single coral `Save`, honest outbox sync badge `Queued -> Synced`).
- **Phone (`390 px`):** Airbnb-minimal vertical month grid per property (property switcher + tap dates → bottom sheet with single `Save` — never a horizontal Gantt on phone).
- Every ARI save validates `date_from >= today` (rejecting past dates cleanly), writes `property_calendar_day`, and immediately enqueues a delta entry (`availability` and/or partial `restrictions`) into `pms_ari_outbox` inside the same Postgres transaction so Channex stays authoritative without DB polling.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` (tokens only, 12px spacing, one Save per form, no inline styles, no raw hex, works without JS via form submit, CS/EN parity, zero em dashes, zero horizontal scroll at 390/768/1280).
Channex rules (from Evan Davies's skill): never push past dates; availability is separate from restrictions; partial restriction updates send only changed fields; prices stored in minor units (`price_minor`) so there is one source of truth between what the host sees and what Channex receives.

## 3. Files

| Path | Action | What |
|---|---|---|
| `static/pms-calendar.css` | create | Token-only CSS for desktop multi-property grid, booking compliance dots, right-side ARI edit panel, and Airbnb-minimal 390px vertical month view (light mode only, zero raw hex) |
| `go/internal/web/pmscal/store.go` | create | Tenant-scoped loader for apartments, rate plans, `property_calendar_day`, reservations + UbyPort compliance status dots, pending `pms_ari_outbox` sync badge, and atomic `SaveARIRange` (writes `property_calendar_day` + enqueues separate `availability` / partial `restrictions` rows into `pms_ari_outbox` in one tx) |
| `go/internal/web/pmscal/handlers.go` | create | `GET /calendar` (date window + optional `apartment_id` for phone view), `POST /calendar/ari` (CSRF, `HasARI`, validates `date_from >= today` and `date_from <= date_to`, rejects >365-day ranges, writes + enqueues outbox, redirects cleanly with flash) |
| `go/internal/web/pmscal/i18n.json` | create | CS & EN keys (100% parity, zero em dashes) |
| `go/internal/web/pmscal/templates/calendar.tmpl` | create | Light-mode template extending `host_page.html` with desktop timeline + phone vertical month view + single-Save ARI form |
| `go/internal/web/pmscal/calendar_test.go` | create | Thorough tests: cross-tenant `404`, non-Ultra `404`, CSRF check, past-date rejection (`400`/field error), range >365d rejection, price-only edit enqueues `restrictions` ONLY (never clobbers `min_stay` or emits unnecessary `availability`), block-dates edit enqueues `availability=0`, currency minor-unit conversion (`2400 CZK -> 240000`), CS/EN parity, zero inline styles |
| `go/cmd/ubyhost-web/register_web_pmscal.go` | create | Mount `GET /calendar` and `POST /calendar/ari` via `registerRoutes` |

## 4. Steps

1. Create `static/pms-calendar.css`, `go/internal/web/pmscal/i18n.json`, and `templates/calendar.tmpl` strictly honoring `docs/design/design-system.md` (one Save, zero `<style>`/`style=""`, responsive 390/768/1280).
2. Implement `go/internal/web/pmscal/store.go`:
   - Enforce `owner_user_id = $1` on every query.
   - `SaveARIRange` atomically upserts `property_calendar_day` and inserts into `pms_ari_outbox` **only** the changed `kind` (`availability` when open/blocked changed; partial `restrictions` with only non-nil changed fields when price/min-stay/CTA/CTD/stop-sell changed).
3. Implement `go/internal/web/pmscal/handlers.go` and `go/cmd/ubyhost-web/register_web_pmscal.go`.
4. Write comprehensive tests in `go/internal/web/pmscal/calendar_test.go` and run §6 commands.
5. Commit each step (`2138 step k`).

## 5. Do not touch

- Existing read-only iCal calendar endpoint `GET /dashboard/calendar` (`Standard`/`Max` continue using it unchanged).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/web/pmscal/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/web/pmscal/... ./cmd/ubyhost-web/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] Cross-tenant `404`, non-Ultra `404`, and CSRF enforcement verified by tests.
- [ ] Past dates (`date_from < today`) and ranges > 365 days are rejected cleanly with localized field errors.
- [ ] Price-only edit emits a partial `restrictions` outbox entry with `rate` in minor units only (never touching `min_stay`/`stop_sell` or `availability`).
- [ ] Blocking dates emits an `availability` outbox entry (`0`) without clobbering prices.
- [ ] Zero inline styles, CS/EN parity, zero em dashes, `-race` clean.

## 8. Stop and ask

- Any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2138-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
