# Status

Updated: 2026-12-08.

## Done (11-25 to 12-08)
- Havel Copilot (2131–2132): `propose_action_plan`, real `sync_calendars`/`update_property_notes`, `update_stay`, loop fallback, JS stream fixes; `read_guard.py` off by default.
- Python retired (`App/` deleted, 2120); agentic wiring (2119); Havel UX (2104) + Spine 00031/webhooks (2118); Observability Phases 1–2 (`go/internal/obs`, 2111–2116).
- Growth & Max ([plan](../plans/self-signup-pricing-onboarding-20261201.md)): Option A (`229/1908`), `/cenik`, `/signup`→`/welcome`, wizard+QR PDF, Launchpad, Go `actions`/Havel/MCP.
- Go cutover PR #1319 (2040–2085); email i18n (`00029`), TTLock (`00025`), stay journey (2097), check-in auto-filing (2091–2096), Comfy UX (#1335), PDFs (2098–2103).

## Production
- Go-only (`ubyhost-go`/`ubyhost-go-b` blue/green, Caddy, PG 17 goose 31, WAL-G 7d PITR, 14/14 jobs).
- Payments retired (`UBYHOST_PAYMENTS_RETIRED`); Stripe off (`STRIPE_MODE=off`).
- AI: `havel,leon,guide_import` (`guide_translate` off); Go AI Gateway + Havel Copilot (`00030`).

## Next
- Havel/Leon/MCP readiness (`2144`–`2147`, commit `1dbdbb06`): [`2144`](../tasks/2144-mcp-approval-boundary.md) (MCP approval boundary) implemented & in review; follow-ons `2145` (recoverable Havel execution), `2146` (Leon guest chat & Inbox), `2147` (read-only MCP pilot & model spend). MCP mutations & Leon auto-send stay gated.
- White-label PMS ([plan](../plans/pms-whitelabel-channex-20261208.md)): Tracks A–C (`2133`–`2143`, migrations `00032`–`00035`) built & in review (Channex v1, Leon Inbox AI, Inbox/Calendar/Reviews/Admin/`/ultra`, UX mockups); shell/dashboard wiring + UX gate next.
- Go queue ([plan](../plans/go-cutover-executor-queue.md)): **1793**, **0852**; **1730**/**1770** wait on sidecars. [Autopilot](../plans/autopilot-agentic.md): A2 done; A6 cleared with 2120.
- Guest isolation ([plan](../plans/guest-form-isolation.md)): 1834-1839 (#1070); drafts #1072-1073; 1835 (#1071); owner 1837 Q4-5.
- Entry code + guide ([plan](../plans/entry-code-external-guide.md)): runnable 2032, 2035, 1668, 1664. CI 1413-1415, README 1416.
- Go move ([remaining](../plans/go-full-move-remaining.md), [SQLite](../plans/sqlite-retirement.md)): #1010 merged; #1021 open; 1703, 1705 next. Photo volume `/data`: 1640-1641, 1447, 1603, 1650-1652; 1630 drop `guest_details_host`.
- Login wording: 1762-1764 (blocked on 1704).

## Blocked: needs owner, lawyer or council
- Lawyer: legal texts (0005, K-L); stale signed dates (K-F18); secrets K-S10.
- Owner: `uk` in `UBYHOST_GUEST_LANGS`; phone/passkey deploy; crawler Terms §11; add `door_codes` to `UBYHOST_GO_JOB_KINDS`; enable `UBYHOST_MCP_ENABLED` / `UBYHOST_HAVEL_ACTIONS` when ready.

## Owner done
- SES, Turnstile, monitoring, staging, backup drill, 0001 done.
