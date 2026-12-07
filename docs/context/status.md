# Status

Updated: 2026-12-07.

## Done (11-25 to 12-05)
- Python retired & `App/` deleted (2120): Go check clear; `migrations_pg/`, `static/`, `tests/` top-level; Python CI/scripts removed.
- Agentic wiring (2119): exceptions inbox + zero-touch + `stay_event`; `UBYHOST_MORNING_BRIEF_ENABLED` + `/settings/morning-brief`; Trust Ladder UI + gate; `POST /intake/booking-email` (`UBYHOST_INTAKE_SECRET`).
- Havel UX (2104) & Spine 00031 + Webhooks UI (2118): single launcher, 4-chip drawer, Enter `/havel/stream`; `00031_agentic_spine.sql`, `/settings/webhooks`, outbox delivery, `close_leon_loop` MCP prompt.
- Observability Phases 1–2 (`go/internal/obs`, 2111–2116): JSON `slog` + W3C `trace_id`, PII-safe `pgx` tracer, Prometheus histograms + DB gauges, opt-in OTel OTLP/HTTP -> Alloy -> Tempo.
- Growth & Max ([plan](../plans/self-signup-pricing-onboarding-20261201.md)): Option A (`229/1908` Max), `/cenik`, `/signup` → `/welcome` (ARES+RÚIAN), wizard + QR PDF, Launchpad, lifecycle mail, Go `actions`/Havel/MCP.
- Go cutover PR #1319 (2040–2085, `parity_gate.sh` PASS); email i18n (`00029`), TTLock (`00025`), stay journey (2097), check-in auto-filing (2091–2096), Comfy UX (#1335), PDFs (2098–2103) done.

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
