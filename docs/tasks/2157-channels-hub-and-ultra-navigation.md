# 2157 — Channels Hub (`/channels`), Ultra Nav Fixes & Channex Discovery

Status: review
Branch: `cursor/channex-ultra-redesign-2a8e`

## 1. Objective
Make Channex connection immediately discoverable from anywhere in UbyHost Ultra, add a portfolio-level `/channels` hub for 20+ properties, fix `Nav: "channels"` highlights, and fix live Channex `CreateRoomType` validation (`occ_children`/`occ_infants`).

## 2. Context
Live Playwright audit showed zero inbound links to `/apartments/{id}/channels` across all 17 host routes, and live Channex staging API returned HTTP 422 on `POST /api/v1/room_types` because `occ_children` and `occ_infants` were omitted.

## 3. Files
- `go/internal/hostweb/layout/{ultra_nav.go,ultra_nav_test.go,layout.go,i18n.json,i18n_keys.txt}`
- `go/internal/web/pmsweb/{channels.go,channels_deps.go,channels_hub.go,i18n.json,templates/channels.tmpl,templates/channels_hub.tmpl}`
- `go/cmd/ubyhost-web/register_web_pms_channels.go`
- `go/internal/web/properties/{channels_link.go,lists.go,apartment_detail.go,i18n.json,templates/lists.tmpl,apartmentdetail/apartment_detail.tmpl,apartmentdetail/i18n.json}`
- `go/internal/pms/channex/provision.go`
- `static/pms-channels.css`

## 4. Steps
1. Add `Channels` (`/channels`) to Ultra sidebar with EN/CS keys and `p.Nav == "channels"` active highlight.
2. Build `GET /channels` portfolio hub with KPIs, 4-step onboarding bar, desktop table / mobile stacked cards, and direct Connect / Manage / Calendar actions.
3. Upgrade `/apartments/{id}/channels` with OTA pills, 4-step progress strip, and breadcrumb to `/channels`.
4. Add `HasPMS`-gated `Channels` links to `/apartments` rows and `/apartments/{id}` header.
5. Include `occ_children: 0` and `occ_infants: 0` in `channex.Client.CreateRoomType`.

## 5. Do not touch
`go/internal/web/pmscal/*`, `go/internal/web/inbox/*`, `static/pms-calendar.*`, `static/pms-inbox.*`.

## 6. Commands
`cd go && UBYHOST_TEST_DATABASE_URL=... go test -count=1 ./internal/hostweb/layout/... ./internal/web/pmsweb/... ./internal/web/properties/... ./internal/pms/channex/... ./cmd/ubyhost-web/... 2>&1 | tail -30`

## 7. Acceptance
All Go tests pass with Postgres, `/channels` renders cleanly at 390/768/1280px, and live `staging.channex.io` provisioning + iframe exchange succeeds end-to-end.

## 8. Stop and ask
Stop if any non-PMS plan sees Channels links or if Channex staging returns a non-2xx response.

## 9. Report
Write `docs/tasks/2157-report.md`.
