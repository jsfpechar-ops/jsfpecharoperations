# Status

Updated: 2026-12-09.

## Done (11-25 to 12-09)
- Ultra PMS M1–M4 (`2148`–`2156`, migrations `00040`–`00043`): compose env, Inbox + Leon (composer, rail, `InboxBadge`, SSE, autopilot, `/inbox/settings`, OTA journey), `/calendar` timeline + space categories + `/calendar/pricing`, PMS metrics/alerts/drift + `/admin/pms` + 11-route UX gate, `/team`, `/statements`, Ultra billing (dark).
- Havel recoverable execution (`2147`, migration `00039`, #1457); Calendar sync (`2145`–`2146`): `dashboard.sync_calendars` i18n + `_csrf`, sync buttons, 15m poll, 5m bg sync.
- Havel Copilot (`2131`–`2132`); Python retired (`App/` deleted, `2120`); Spine `00031` (`2118`); Observability 1–2 (`2111`–`2116`).
- Growth & Max ([plan](../plans/self-signup-pricing-onboarding-20261201.md)); Go cutover #1319 (`2040`–`2085`); TTLock, stay journey, auto-filing, Comfy UX, PDFs.

## Production
- Go-only (`ubyhost-go`/`ubyhost-go-b` blue/green, Caddy, PG 17 goose 31, WAL-G 7d PITR, 14/14 jobs).
- Payments retired (`UBYHOST_PAYMENTS_RETIRED`); Stripe off (`STRIPE_MODE=off`).
- AI: `havel,leon,guide_import` (`guide_translate` off); Go AI Gateway + Havel Copilot (`00030`).

## Next
- White-label PMS ([plan](../plans/pms-whitelabel-channex-20261208.md)): Owner staging walkthrough + Channex live certification + confirm final Ultra CZK bands before enabling `UBYHOST_ULTRA_PUBLIC=1`.
- Havel/Leon/MCP (`2144`, `2147` merged; migrations `00038`–`00039`): next Leon/Inbox & MCP/spend; mutations & auto-send gated.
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
