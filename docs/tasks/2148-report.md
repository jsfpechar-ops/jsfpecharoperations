# 2148 report

Status: blocked
Executor: Haiku 5.5 | Base: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302

## Files changed (uncommitted and unpushed, per owner instruction)

- `go/internal/web/pmscal/pricing_handlers.go`: added `PricingRatePlanPostHandler`, `PricingRulePostHandler`, `PricingRuleDeleteHandler`. Notice handling accepts `notice=saved|deleted`. Every write is CSRF-checked (403) and owner-scoped; unknown or foreign ids return 404.
- `go/internal/web/pmscal/templates/pricing.tmpl` (new): three `ui-section-card` cards, one `ui-btn-primary` (category create), inline `?` help per card.
- `go/internal/web/pmscal/templates/calendar.tmpl`: head and secondary link, 14-day multi-property grid (price cells with `data-apt-id` and `data-day`, booking bars with channel badge, summary, compliance dot, `details` drawer with Open stay, Open inbox, unit move form when more than one apartment). Phone month and ARI panel kept, the panel's single `ui-btn-primary` retained.
- `go/internal/web/pmscal/i18n.json`: CS and EN keys added with parity.
- `static/pms-calendar.css`: token-only timeline, nav, help, and list rules. Desktop overflow changed to `overflow-x: auto`.
- `static/pms-calendar.js` (new): pointer drag-select on price cells that fills `apartment_id`, `date_from`, `date_to` in the ARI form.
- `go/cmd/ubyhost-web/register_web_pmscal.go`: routes for assign-unit, pricing GET, category, unit-category, rate-plan, rule, rule delete.
- `go/internal/web/pmscal/pricing_invariants_test.go` (new): pricing template invariants and key parity.

## Commands (last 5 lines)

- `gofmt -l internal/web/pmscal` : no output
- `go test -race -count=1 ./internal/web/pmscal/...` (Postgres 17): `ok ... pmscal 1.308s`, all 14 existing tests and `TestPricingDesignSystemAndI18n` pass.
- `go vet ./cmd/ubyhost-web/` : fails in `register_web_agency.go` (`team.TeamPageHandler` undefined). That file is untracked work from another brief, not part of this change.

## Section 7 acceptance

- [ ] Desktop multi-property timeline: built in templates, not yet checked in a browser.
- [x] Phone month kept (existing block, `.pmscal-desktop` hidden under 1024px).
- [ ] `/calendar/pricing` CRUD with cross-tenant 404 and CSRF tests: handlers exist, Postgres tests not written.
- [ ] All tests pass under `-race`: existing and invariant tests pass. The Postgres pricing CRUD, cross-tenant, CSRF, and derived-propagation tests from the brief are not written.

## Deviations

Done: steps 1 to 4 (handlers, templates, i18n, CSS, JS, routes, invariant test).
Left: step 5 (Postgres pricing CRUD, cross-tenant 404, CSRF 403, derived propagation tests in `timeline_pricing_pg_test.go`), the browser test, and screenshots at 390, 768 and 1280 px for the UX gate.

- `pricing.tmpl` offers `non_refundable` and `derived` only, as the owner spec said. The card title still says "Flexible", which does not match the accepted values, so one of them needs a decision.
- Derived plan currency uses the parent's currency, falling back to `CZK`. The SQL hardcodes `plan_kind='derived'`, so the chosen kind is not persisted.
- The brief's `.TimelineRows` is `.Timeline` in code. "Open stay" links to the calendar window at the stay start, because no stay detail route exists.
- Route wiring in `register_web_pmscal.go` was added although the brief did not list that file.
- Git: the executor brief asks for commits and a PR. The owner asked for no commit or push, so nothing was committed.

## Questions (answered by the owner, recorded here)

- `RuleKind`: `weekend`, `seasonal`, `channel_markup`. Used in the form and validated.
- `ChannelCode`: `ALL`, `BDC`, `ABB`, `VRB`, `DIRECT`. Used in the form and validated.
- Non-refundable discount is a negative `OffsetBps` (`-10` percent is stored as `-1000`).

## Owner steps left

1. Decide whether the derived plan card should offer `flexible`, then decide how `plan_kind` should be stored (the SQL currently ignores it).
2. Run the layout-lint browser test and review the 390, 768 and 1280 px screenshots for `/calendar` and `/calendar/pricing` (UX gate).
3. Resolve the `register_web_agency.go` vet failure from the other in-progress brief before merging.
