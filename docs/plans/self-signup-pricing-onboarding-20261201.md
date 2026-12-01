# Self Sign-Up, Pricing & Layman-First Onboarding Plan (2026-12-01)

Owner-approved plan and Go-first implementation covering the full acquisition, self sign-up, layman onboarding, 30-day retention, and Max superpower loop.

## 1. Locked Owner Decisions (2026-12-01)

1. **Pricing (Option A) + TTLock decoy checkbox:**
   - Standard: `149 / 119 / 99 Kč/mo`, `1 190 / 950 / 790 Kč/yr` (`99 / 79 / 66 Kč/mo`, −33%).
   - Max extra: `80 / 59 / 39 Kč/mo`, `718 / 570 / 370 Kč/yr` → Max total `229 / 178 / 138 Kč/mo`, `1 908 / 1 520 / 1 160 Kč/yr` (`159 / 127 / 97 Kč/mo`).
   - Keep the inline TTLock checkbox (`+49 Kč/mo` / `+470 Kč/yr`) inside Standard so hosts immediately see how small the jump to Max is (`+21 Kč/mo` yearly on 1–4 apts; Max is strictly cheaper than Standard+TTLock from apartment #10 onward).
   - **Unit economics check (Band 3, 10+ apts):** Fixed infra is `~$55/mo (~1 260 Kč/mo)` (`$44` prod Lightsail + `$7` test + `$10/yr` Cloudflare + SES/S3). Variable cost on Max is `~5–18 Kč/apt/mo` (local Tesseract OCR = `$0`, TTLock = `$0`, capped Claude API). At Band 3 (`97 Kč/mo` yearly / `138 Kč/mo` monthly), Max still yields `>80%` gross margin while closing multi-property managers onto Max.
2. **Featured card on `/cenik`:** Highlight **Max** (`Nejoblíbenější`) with coral primary CTA; Standard uses clean secondary CTA.
3. **Trial start rule:** Keep immediate 30-day trial on email verification (guests can check in and hosts can use manual filing + house book right away without UbyPort).
4. **Value-first wizard order:** `Welcome → 1. Operator & Property → 2. Guest Link & 30s Test Run → 3. Calendar → 4. UbyPort Police → Done`.
5. **Mandatory operator in Step 1:** Kept mandatory for GDPR/data processing, powered by inline 1-click IČO → ARES + 1-box RÚIAN address search and `15:00`/`10:00` defaults (~35 seconds total).
6. **Lifecycle emails:** Strictly respect `onboarding_emails_opt_out`, hard-capped at 3 setup tips (`+24h` / `+3d` / `+7d`), plus enriched Day 23 / 27 / 30 trial reminders.
7. **Max superpowers:** Confirm local Tesseract OCR (already in `go/Dockerfile`), gate unlimited AI guide import to Max (1 starter import on Standard), ship Printable QR Door Card PDF, `go/internal/actions` core, Agentic Havel AI confirm-card actions, and flag-gated UbyHost MCP Server (`UBYHOST_MCP_ENABLED=1`, Max-only).

## 2. Delivered Workstreams (Go-First)

- **B1–B3 (`pricing, billing, public`):** Option A rates in `go/internal/billing/quote.go` & `catalog_pages.json` + parity test; `/predplatne` copy hygiene + trial usage recap + Max highlight; header `Vyzkoušet zdarma` CTA & `product.tmpl`/`guide.tmpl` dead-end fixes; full `/cenik` redesign (presets, crossed-out prices, savings, TTLock-to-Max nudge, 30-day timeline, comparison matrix, 4-tile strip, UBY-WS FAQ #10).
- **B4 (`signup, auth, mail`):** Plan/trial summary pill & dedicated signup hero on `/signup`; inbox openers (Seznam/Gmail/Outlook/iCloud/Centrum) + edit/resend on `/signup/sent`; removed fabricated workspace jargon from `auth_signup.go`; warm `/signup/verify` redirecting to `/welcome`.
- **B5–B7 + M1 (`onboarding, qr`):** `/welcome` (10s visual workflow + read-only 60s tour), `/welcome/property` + `/welcome/ares` (mandatory operator via 1-click ARES + 1-box RÚIAN + atomic creation), reordered wizard (`property → guest_link → calendar → police → done`), Step 2 phone preview + inline 30s test run + tabbed message, Step 3 guided calendar + public-URL guard, Step 4 2-option UbyPort triage + open SVG letter + UBY-WS request helper, celebratory `done` + `GET /apartments/{id}/qr-card.pdf`.
- **B8 (`hostweb, layout, customers`):** Dashboard welcome card + 4-milestone Launchpad, one-time First Guest & First UbyPort Receipt celebrations, quiet sidebar trial countdown pill, and 30-day read-only `/admin` activation funnel.
- **B9 (`lifecyclemail, billingjob, mail`):** 3-tip-cap cadence (`+24h` / `+3d` / `+7d`), manual-stay & `UBY-WS` rules, deep wizard links, and enriched Day 23/27/30 trial emails with `TrialStats` action panel.
- **M1–M4 (`actions, mcp, ai`):** `GuideAIPlanTier` Max perk on `guide_import`, `go/internal/actions` (6 owner-scoped actions with dry-run & audit), Agentic Havel confirm-card actions (`POST /havel/action/confirm`), and flag-gated UbyHost MCP JSON-RPC 2.0 server (`POST /mcp`, `GET/POST /settings/mcp` token management, SHA-256 hashed bearer tokens).

## 3. Rollout Switches (Owner)

- `UBYHOST_SIGNUP_ENABLED=1` — enables `/signup` and public header/CTA links.
- `UBYHOST_LIFECYCLE_MAIL=1` — enables the 3-tip setup email cadence (respects `onboarding_emails_opt_out`).
- `UBYHOST_HAVEL_ACTIONS=1` — enables Agentic Havel confirm-card actions (also auto-enabled for active Max accounts).
- `UBYHOST_MCP_ENABLED=1` — enables `POST /mcp` and `/settings/mcp` for active Max accounts.
- `UBYHOST_AI_TEST_EMAILS=""` — ensure empty in production so local Tesseract OCR unlocks for all active Max hosts.
