# 2141 report: Ultra billing tier, public `/ultra`

Status: review. Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Not pushed (per instruction).

## Files changed

- `go/internal/billing/quote.go`: `ultra` in `plans`; `ultraExtra` (151/141/131 monthly, 1690/1550/1410 yearly); `Price.Ultra` with `omitempty`; TTLock now charged only for `standard` (`max` and `ultra` include it).
- `go/internal/billing/quote_test.go`: `TestQuoteUltra` (0, 1, 4, 5, 9, 10, 25 apartments, month and year), band marginals, whitelabel, discounts, TTLock at 0 extra. Existing tests untouched.
- `go/internal/web/public/catalog_ultra.json` (new): CS and EN copy, identical key sets, no dashes.
- `go/internal/web/public/templates/pages/ultra.tmpl` (new, 110 lines).
- `go/internal/web/public/pages_ultra.go` (new, 66 lines): `UltraHandler`, rates read from `billing.Quote`.
- `go/internal/web/public/pages_ultra_test.go` (new, 121 lines).
- `go/cmd/ubyhost-web/register_web_public.go`: `GET /ultra` beside `/cenik`.

## Command tails

- `go test -race -count=1 ./internal/billing/... ./internal/web/public/... ./cmd/ubyhost-web/...`: all three `ok`.
- `go vet` on the same packages: exit 0.
- `gofmt -l`: no output.
- `python3 scripts/context_lint.py`: `context lint: OK` (existing WARN lines, not from this change).

## Rates (indicative, owner review)

| Band | Monthly (Kc/apt) | Yearly, per month |
|---|---|---|
| 1 to 4 | 300 | 240 |
| 5 to 9 | 260 | 208 |
| 10+ | 230 | 183 |

Yearly is 2880/2500/2200 Kc per apartment, which is 20% under monthly.

## Acceptance (section 7)

- [x] Standard and Max fixtures pass untouched. Ultra covered across all bands.
- [x] `/ultra` renders CS and EN with canonical, OG and hreflang, light mode, no tracking cookies, no dashes, no inline styles.
- [ ] `/cenik` cross-link: not done, see deviations.
- [x] Section 6 commands pass.

## Deviations

1. No `/cenik` cross-link. `pricing.tmpl` (353 lines) was off-limits for this run, so the card is deferred.
2. `catalog_pages.json` not edited. `/ultra` copy lives in `catalog_ultra.json`, and shared header, footer and privacy text still come from `catalog_pages.json`.
3. No JSON-LD on `/ultra`. Adding one needs a new `pagePrints` entry in `pages_golden_test.go`.
4. Browser layout lint (`test_layout_lint_browser.py`) and the 390, 768 and 1280 px screenshots were not run. They are required before merge by the AGENTS.md template and UX rules.

## Owner sign-off

The Ultra rates (300/260/230 monthly, 240/208/183 yearly) are marked indicative in `quote.go`. Confirm them before production deploy.
