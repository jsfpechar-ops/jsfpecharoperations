# 2134: Self-Serve Headless Channel iFrame (`Properties -> Channels`) & Certification Readiness Tests

Status: blocked
Depends on: 2133 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Build the self-serve **Channels** page per apartment (`GET /apartments/{id}/channels`, `POST /apartments/{id}/channels/connect`, `POST /apartments/{id}/channels/sync`) that provisions the apartment in Channex on first use and embeds Channex's headless Channel iFrame (`BDC,ABB,VRB`), strictly gated behind `billing.Capabilities.HasPMS`, plus a dedicated Channex certification-scenario test suite verifying every required certification case (single/multi-date availability, multi-rate restrictions, new/modified/cancelled booking revisions + ACK).

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Design rules: `docs/design/design-system.md` (one shell `host_page.html`, tokens only, `ui-section-card` + `ui-kv`, `12 px` minimum spacing, one primary coral CTA, help under `?`, light mode only, works without JS for connect/sync forms, zero sideways scroll at 390/768/1280, EN + CS parity, no em dashes in user-visible copy).
Security rules: cross-tenant `404` on foreign `apartment_id`; strict CSP `frame-src` allowlist for configured Channex host only (`staging.channex.io` / `app.channex.io`), never wildcard; CSRF + login on all POSTs.

Exact anchors (verify before editing):
- `go/internal/web/properties/apartment_detail.go`: grep `func ` to locate property sub-nav / links
- `go/internal/hostweb/layout/shell.html:1`: `<!doctype html>` (read-only reference for layout usage)

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/pmsweb/channels.go` | create | Handlers for `GET /apartments/{id}/channels`, `POST /apartments/{id}/channels/connect` (provisions workspace/property/room/rate plan + mints one-time iFrame token), `POST /apartments/{id}/channels/sync` (triggers manual feed pull); enforces `billing.Capabilities.HasPMS` and owner-scoped `apartment_id` (`404` cross-tenant) |
| `go/internal/web/pmsweb/i18n.json` | create | CS & EN keys for Channels page (zero em dashes, parity verified by test) |
| `go/internal/web/pmsweb/templates/channels.tmpl` | create | Light-mode Wolt-calm `ui-section-card` + `ui-kv` page showing connection status, native TTLock & canonical Guest Guide info, and responsive sandboxed Channex headless iFrame container |
| `go/internal/web/pmsweb/channels_test.go` | create | Tests: cross-tenant `404`, non-Ultra `404`, CSRF enforcement, connect provisioning idempotency, iFrame URL restricted to configured Channex origin, CS/EN i18n parity + no-em-dash assertion |
| `go/internal/pms/certification_test.go` | create | Automated Channex PMS Certification scenario suite matching `docs.channex.io/api-v.1-documentation/pms-certification-tests`: (1) multi-rate restrictions update batching, (2) single-date availability decrement on booking, (3) new → modified → cancelled booking revision lifecycle with PII-before-ACK & idempotent duplicate delivery |
| `go/cmd/ubyhost-web/register_web_pms_channels.go` | create | Register `GET/POST /apartments/{id}/channels*` routes via `registerRoutes` |

## 4. Steps

1. Create `go/internal/web/pmsweb/i18n.json` (CS + EN parity, concise labels, help text under `?`, no em dashes).
2. Create `go/internal/web/pmsweb/templates/channels.tmpl` using existing host tokens and components (`ui-page-narrow`, `ui-section-card`, `ui-kv`, `ui-kv-row`, `ui-btn-primary`, `ui-btn-secondary`) — zero `<style>` or inline `style=""` attributes, zero raw hex colours.
3. Create `go/internal/web/pmsweb/channels.go` and `go/cmd/ubyhost-web/register_web_pms_channels.go`:
   - Check login (`hostweb.Login`), check `billing.ResolveCapabilities(...)` (`!caps.HasPMS` → `404`), verify apartment ownership (`owner_user_id = host.OwnerUserID`, else `404`).
   - On `POST /apartments/{id}/channels/connect`: verify CSRF, call `pms.ProvisionWorkspace` + `pms.ProvisionApartment`, mint one-time token via Channex, and render the page with the embedded headless Channel iFrame (`channels=BDC,ABB,VRB`).
   - Add `Content-Security-Policy` / safe iframe attributes (`referrerpolicy="no-referrer"`, allowlist only the configured `CHANNEX_APP_URL` host).
4. Write `go/internal/web/pmsweb/channels_test.go` (including cross-tenant 404, non-Ultra 404, CSRF failure, i18n parity, no inline styles, no em dashes).
5. Write `go/internal/pms/certification_test.go` exercising the full Channex certification flow end-to-end against a mock Channex server (verifying exact ARI batch shapes, `<= 20/min` throttling, and new/modified/cancelled booking revisions + ACK).
6. Run §6 commands and commit each step (`2134 step k`).

## 5. Do not touch

- Do not alter `Standard`/`Max` navigation or existing apartment pages yet (adaptive `Ultra` nav lands in Brief `2136`).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/web/pmsweb/... ./internal/pms/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/web/pmsweb/... ./internal/pms/... ./cmd/ubyhost-web/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] Cross-tenant request to `/apartments/{other_id}/channels` returns `404`.
- [ ] Non-Ultra (`Standard`/`Max`) request returns `404`.
- [ ] Channel iFrame URL only ever points to the configured Channex host with URL-encoded one-time token and `app_mode=headless`.
- [ ] `certification_test.go` passes every Channex certification scenario (ARI batching, single-date availability, multi-rate restrictions, new/modified/cancelled revisions + PII-before-ACK).
- [ ] CS/EN i18n keys match 100%, zero em dashes, zero inline styles, all §6 commands pass.

## 8. Stop and ask

- Any anchor not found or any test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2134-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
