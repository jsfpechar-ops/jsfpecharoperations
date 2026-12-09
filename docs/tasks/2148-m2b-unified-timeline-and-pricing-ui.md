# 2148: Mews-Grade Unified Multi-Property Timeline (/calendar) & Pricing/Multi-Unit UI (/calendar/pricing) (Phase M2b)

Status: done
Depends on: 2147 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Upgrade `/calendar` (`go/internal/web/pmscal/`) to a Mews-grade Unified Multi-Property Timeline on desktop (`1024px+`) combining horizontal multi-flat booking bars (channel badge, guest summary, live UbyPort compliance dot, quick stay/inbox drawer + unit assignment for multi-unit stays) WITH inline nightly prices and drag-select bulk ARI edits — while preserving Airbnb-minimal vertical month per property on 390px phone — and add `/calendar/pricing` to manage Space Categories, Derived Rate Plans (Flexible / Non-Refundable), and Weekend/Seasonal/Channel Pricing Rules.

## 2. Context

Migration `00041` and `go/internal/pms/inventory.go` + `go/internal/pms/pricing.go` are ALREADY implemented.
Design rules (`docs/design/design-system.md`):
- Tokens only (`static/tokens.css`), ZERO raw hex/rgb/hsl, ZERO `<style>` or `style=""`, ZERO dark-mode queries, ZERO em dashes (`—`/`–`) in templates/CSS/i18n.
- At most ONE `ui-btn-primary` per page; >= 12px (`var(--space-4)`) gaps between buttons; labels above inputs; works 100% without JS.
- Desktop `1024px+`: multi-property 14-day horizontal grid + right-side `ui-section-card` ARI editor (`Prev / Today / Next` navigation).
- Phone `390px`: Airbnb-minimal vertical month per selected property (NEVER a sideways Gantt on phone!).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/pmscal/store.go` | edit | Add multi-property timeline booking bar loader (reservations + channel + UbyPort compliance status + linked inbox thread ID) + `PropagateDerivedRatePlansTx` hook inside `ApplyARIEdit`. |
| `go/internal/web/pmscal/page.go` | edit | Build multi-property timeline rows (`TimelineRow`, `BookingBar`, `TimelineCell`) alongside existing single-property `Days` for phone month view + date window navigation (`?start=YYYY-MM-DD`). |
| `go/internal/web/pmscal/handlers.go` | edit | Wire `start` date parameter, `POST /calendar/assign-unit` (calling `pms.AssignReservationUnit`), and pricing sub-page handlers. |
| `go/internal/web/pmscal/pricing_handlers.go` | create | `GET /calendar/pricing`, `POST /calendar/pricing/category`, `POST /calendar/pricing/unit-category`, `POST /calendar/pricing/rate-plan`, `POST /calendar/pricing/rule`, `POST /calendar/pricing/rule/{id}/delete` (all capability-gated `HasARI`, CSRF-checked, tenant-scoped). |
| `go/internal/web/pmscal/templates/calendar.tmpl` | edit | Unified multi-property desktop timeline with booking bars + compliance dots + quick drawer + clickable/drag-selectable price cells + right ARI panel; phone Airbnb-minimal vertical month. |
| `go/internal/web/pmscal/templates/pricing.tmpl` | create | Wolt narrow `ui-page-narrow` / `ui-section-card` UI for Space Categories, Derived Rate Plans, and Pricing Rules. |
| `go/internal/web/pmscal/i18n.json` | edit | CS & EN parity keys (zero em dashes). |
| `static/pms-calendar.css` | edit | Token-only responsive CSS for 390/768/1280px (zero raw colors, zero horizontal overflow on 390px). |
| `static/pms-calendar.js` | create | Progressive enhancement: drag-select date cells to populate ARI form `apartment_id`, `date_from`, `date_to` + quick booking drawer toggle. |
| `go/internal/web/pmscal/timeline_pricing_pg_test.go` | create | Real Postgres 17 integration tests for multi-property timeline loading, UbyPort compliance dot computation, unit reassignment, pricing CRUD, CSRF, cross-tenant 404, and design-system invariants. |

## 4. Steps

1. Read existing `go/internal/web/pmscal/*` and `static/pms-calendar.css` first so zero existing tests break.
2. Extend `store.go`, `page.go`, `handlers.go` with multi-property timeline + `AssignReservationUnit` + derived rate plan propagation.
3. Add `pricing_handlers.go`, `templates/pricing.tmpl`, updated `templates/calendar.tmpl`, `i18n.json`, `static/pms-calendar.css`, and `static/pms-calendar.js`.
4. Prove every SQL path in `timeline_pricing_pg_test.go` against real Postgres 17 under `-race`.

## 5. Do not touch

- Do NOT break any existing test in `go/internal/web/pmscal/`.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/web/pmscal/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Desktop `/calendar` renders multi-property horizontal timeline with booking bars, channel badge, live UbyPort compliance dot, quick stay/inbox links, inline nightly prices, and drag-select ARI editing.
- [ ] Phone `/calendar` keeps Airbnb-minimal vertical month per property with zero sideways scroll.
- [ ] `/calendar/pricing` manages Space Categories, Derived Rate Plans, and Pricing Rules with cross-tenant 404 & CSRF protection.
- [ ] All tests pass under `-race` against real Postgres 17.

## 8. Stop and ask

- Any existing `pmscal` test breaks.

## 9. Report

Write `docs/tasks/2148-report.md` and set `Status: review`.
