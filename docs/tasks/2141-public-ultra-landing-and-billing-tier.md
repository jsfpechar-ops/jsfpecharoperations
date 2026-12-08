# 2141: Public Product Split (`ubyhost.com/ultra`), `/cenik` Quiet Link & `ultra` Billing Tier

Status: review
Depends on: 2140 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Ship the clean **two-products-outside** commercial split:
1. Add the `ultra` plan to `go/internal/billing/quote.go` (keeping every existing `standard` and `max` golden fixture **100% unchanged**, priced per apartment/unit with graduated volume bands configurable in `quote.go` + full new unit tests).
2. Add the dedicated public landing page **`GET /ultra`** (CS + EN, light mode, SEO metadata, zero tracking cookies, zero em dashes, PostHog cookieless parity with public pages) positioning `UbyHost Ultra` as the complete Czech STR OS (Airbnb + Booking.com + Vrbo channel sync, Unified Inbox + Leon AI, native TTLock, automatic UbyPort & stay fees).
3. Add a single calm, non-intrusive cross-link card at the bottom of `/cenik` ("Potřebujete i channel manager a sjednocený inbox? Podívejte se na UbyHost Ultra →") so core `Standard`/`Max` compliance buyers stay completely focused.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: Privacy first — no tracking cookies, write "no tracking cookies" never "no cookies" (#2, #9); light mode only (#6); CS/EN parity + zero em dashes (#9); preserve existing `quote_fixtures.json` & `pages_golden_test.go` behavior for `Standard`/`Max` (update `/cenik` golden fixtures cleanly if `/cenik` markup changes).

Exact anchors (verify before editing):
- `go/internal/billing/quote.go:22`: `var plans = map[string]bool{"standard": true, "max": true}`
- `go/internal/web/public/pages_pricing.go`: grep `func ` to locate `/cenik` handler
- `go/internal/web/public/templates/pages/pricing.tmpl`: end of pricing sections
- `go/cmd/ubyhost-web/register_web_public.go`: grep `/cenik` to locate public route registration

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/billing/quote.go` | edit | Support `"ultra"` plan in `plans` + per-apartment `ultraExtra` rates (monthly/yearly, TTLock included like Max) while keeping `standard` and `max` math 100% identical |
| `go/internal/billing/quote_test.go` | edit | Add comprehensive `ultra` quote tests (0, 1, 4, 5, 9, 10, 25 apartments; monthly & yearly; discounts) while keeping all existing `quote_fixtures.json` assertions green |
| `go/internal/web/public/templates/pages/ultra.tmpl` | create | Dedicated `GET /ultra` public landing page (CS + EN, light mode, hero, 5-feature showcase, Hostivio-style workflow strip, transparent per-unit pricing block, FAQ, CTA) |
| `go/internal/web/public/pages_ultra.go` | create | Handler for `GET /ultra` (CS/EN cookie/query lang resolution, SEO meta, cookieless PostHog parity matching `pages_pricing.go`) |
| `go/internal/web/public/catalog_pages.json` | edit | Add CS & EN copy keys for `/ultra` and the 1-line `/cenik` footer cross-link (zero em dashes, "no tracking cookies" rule respected) |
| `go/internal/web/public/templates/pages/pricing.tmpl` | edit | Add quiet bottom cross-link strip to `/ultra` (gated or subtle; update pricing golden snapshots cleanly) |
| `go/internal/web/public/pages_ultra_test.go` | create | Tests for `GET /ultra` (CS/EN rendering, 200 OK, canonical/OG meta, zero em dashes, no tracking cookie headers, no raw secrets) |
| `go/cmd/ubyhost-web/register_web_public.go` | edit | Register `GET /ultra` next to `/cenik` |

## 4. Steps

1. Update `go/internal/billing/quote.go` and `quote_test.go` to add `"ultra"` per-apartment pricing (use owner-confirmed `300 Kč/unit/mo` base or configurable Option A + Ultra delta — confirm exact bands with owner before go-live; document placeholder rate clearly in comment) and verify all existing `quote_fixtures.json` tests pass unchanged.
2. Create `go/internal/web/public/templates/pages/ultra.tmpl`, `pages_ultra.go`, `pages_ultra_test.go`, and add CS/EN copy to `catalog_pages.json`.
3. Add the quiet bottom `/ultra` link in `pricing.tmpl` and update affected pricing golden snapshots cleanly if needed.
4. Register `GET /ultra` in `go/cmd/ubyhost-web/register_web_public.go`.
5. Run §6 commands (including `marketing_seo_test.go` and `pages_golden_test.go`!) and commit each step (`2141 step k`).

## 5. Do not touch

- Existing `Standard` and `Max` pricing rates (`149/119/99` and `229/178/138`).
- Guest registration pages (`/l/...`).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/billing/... ./internal/web/public/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/billing/... ./internal/web/public/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] All existing `Standard` & `Max` billing golden tests pass untouched; `ultra` per-unit quotes tested across all bands.
- [ ] `GET /ultra` renders cleanly in CS & EN with valid SEO/OG metadata, light mode, zero tracking cookies, and zero em dashes.
- [ ] `/cenik` remains calm and focused on `Standard`/`Max` with one quiet cross-link to `/ultra`.
- [ ] All §6 commands pass cleanly.

## 8. Stop and ask

- Exact final `ultra` CZK pricing bands (monthly/yearly) need owner confirmation before production deploy.
- Any anchor in §2 not found verbatim.

## 9. Report

Write `docs/tasks/2141-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations, owner pricing sign-off note. Set `Status: review`.
