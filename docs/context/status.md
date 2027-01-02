# Status

Updated: 2027-01-02.

## Done (12-05 to 12-18)
- Filing & iCal reliability: fixed concurrent iCal insert race (`K-F05`) and atomic `moved_after_report` alert (`K-F16`); verified/closed `K-F11`, `K-F14`, `K-F15`.
- Python `App/` retired (#1428, 2120); Lightsail SQLite/Python paths & dead Go `notported` removed (#1879); consolidated formatted regression tests (#1880).
- Ultra PMS M1–M4 (`2148`–`2156`, #1463, migrations `00040`–`00054`): Channex PMS, Inbox + Leon Matrix, `/calendar` ARI + pricing, Cleaner turnover, Journey, `/team`, `/statements`, standard-only trial, Ultra billing (dark), V2 mobile polish (#1462, #1864).
- Property Settings 8-row hub & sub-pages (`2163`–`2166`, #1582); TTLock custom early/late hours 0–6 h (#1585), entry-code instructions & order (#1588), unit-move PIN revoke (#1868).
- Go mail warm stationery facelift & unified `RenderShell` (#1865); Havel recoverable execution (`2147`, #1457); arriving-first Today (#1642); watchdog alert fix (#1490).

## Production
- Go-only (`ubyhost-go`/`ubyhost-go-b` blue/green, Caddy, PostgreSQL goose `00054`, WAL-G 7d PITR, 14/14 jobs); SQLite rollback retired.
- Payments retired (`UBYHOST_PAYMENTS_RETIRED`, code/data kept); Stripe off (`STRIPE_MODE=off`).
- AI: `havel,leon,guide_import` (`guide_translate` off); Go AI Gateway + Havel Copilot (`00030`).

## Next
- Jan 2027 simplification ([plan](../plans/go-simplification-jan2027.md), rev 2027-01-02): Wave 0 **2183** (CI `go-layout-lint` gate), **2184** (Go recovery docs) + owner drill; Wave 1 **2181** → **2180**/**2185** → **2182**/**2186** → `2187` (Tier A). `00055`/resize/UI held.
- PMS ([plan](../plans/pms-whitelabel-channex-20261208.md)): gated Wave 2 sub-briefs after Havel/cleaning/copy scope.
- Open PR backlog: merge green #1866/#1867/#1869 + Dependabot #1870/#1872–#1875; rerun #1871 deadlock flake.
- Remaining verified debt: `K-UX-INK` (`--ink-faint` AA contrast), `K-PG04` (PG key rotation), `K-P04`/`K-P05` (plaintext PII / dead doc columns), `K-O01`/`K-O02`/`K-O05`, `K-STG-WAF`, server SQLite archive delete (S12, 30d after S11).

## Blocked: needs owner, lawyer or council
- Lawyer: legal texts (0005, `K-L01`–`K-L10`), stale signed dates (`K-F18`), vendor DPAs (`K-P02`, `K-P03`, `K-P07`).
- Owner: revoke CF token (`K-SEC-TOKEN`); confirm `UBYHOST_SECRET_KEY` rotation (`K-S10`), `ubyhost_app` DSN (`K-S11`), CF AOP (`K-S14`), `production` deploy branch (`K-S15`); `uk` in `UBYHOST_GUEST_LANGS`; enable `UBYHOST_MORNING_BRIEF_ENABLED` / `UBYHOST_INTAKE_SECRET` / `UBYHOST_MCP_ENABLED` / `UBYHOST_HAVEL_ACTIONS` when ready.

## Owner done
- SES, Turnstile, monitoring, staging, backup drill, 0001 done.
