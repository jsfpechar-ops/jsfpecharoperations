# Status

Updated: 2026-12-08.

## Done (11-25 to 12-08)
- Havel Copilot (2131–2132): `propose_action_plan` schema + aliases, real `sync_calendars`/`update_property_notes`, `update_stay` validation/overrides, loop wrap-up fallback, 9 tool labels, JS stream fixes; `read_guard.py` off by default.
- Python retired (`App/` deleted, 2120); agentic wiring (2119: exceptions, zero-touch, morning brief, trust ladder, booking-email intake); Havel UX (2104) + Spine 00031/webhooks (2118).
- Observability Phases 1–2 (`go/internal/obs`, 2111–2116): `slog`+`trace_id`, `pgx` tracer, Prometheus, opt-in OTel.
- Growth & Max ([plan](../plans/self-signup-pricing-onboarding-20261201.md)): Option A (`229/1908`), `/cenik`, `/signup`→`/welcome`, wizard+QR PDF, Launchpad, Go `actions`/Havel/MCP.
- Go cutover PR #1319 (2040–2085); email i18n (`00029`), TTLock (`00025`), stay journey (2097), check-in auto-filing (2091–2096), Comfy UX (#1335), PDFs (2098–2103).

## Production
- Go-only (`ubyhost-go` / `ubyhost-go-b` blue/green, Caddy 100% Go, Postgres goose 31, WAL-G 7-day PITR + encrypted nightly backups, 14/14 job kinds on Go).
- Payments retired (`UBYHOST_PAYMENTS_RETIRED`); Stripe off (`STRIPE_MODE=off`; disable prod webhook in Stripe Dashboard).
- AI: `havel,leon,guide_import` (`guide_translate` off); Go AI Gateway + Havel Copilot (`00030`) done.

## Next
- Go queue ([plan](../plans/go-cutover-executor-queue.md)): **1793**, **0852**; **1730**/**1770** wait on sidecars. [Autopilot](../plans/autopilot-agentic.md): A2 done; A6 (Python job retirement) cleared with 2120.
- Guest isolation ([plan](../plans/guest-form-isolation.md)): 1834-1839 (#1070); drafts #1072-1073; 1835 (#1071); owner 1837 Q4-5.
- Entry code + guide ([plan](../plans/entry-code-external-guide.md)): runnable 2032, 2035, 1668, 1664. CI 1413-1415, README 1416.
- Go move ([remaining](../plans/go-full-move-remaining.md), [SQLite](../plans/sqlite-retirement.md)): #1010 merged; #1021 open; 1703, 1705 next. Photo volume `/data`: 1640-1641, 1447, 1603, 1650-1652; 1630 drop `guest_details_host`.
- Login wording: 1762-1764 (blocked on 1704).

## Blocked: needs owner, lawyer or council
- Lawyer: legal texts (0005, K-L); stale signed dates (K-F18); secrets K-S10.
- Owner: `uk` in `UBYHOST_GUEST_LANGS`; phone/passkey deploy; crawler Terms §11; add `door_codes` to `UBYHOST_GO_JOB_KINDS`; enable `UBYHOST_MCP_ENABLED` / `UBYHOST_HAVEL_ACTIONS` when ready.

## Owner done
- SES, Turnstile, monitoring, staging, backup drill, 0001 done.
