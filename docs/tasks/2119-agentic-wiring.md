# 2119: Wire Exceptions Inbox + Zero-Touch Telemetry, Morning Brief, Property Trust Ladder, and Booking-Email Intake

Status: review
Depends on: 2118 | Base commit: 9ab2860b9 | Branch: cursor/2119-agentic-wiring-ac46
Executor: Haiku 5.5 (split by workstream; Orchestrator handles >350-line surgical edits)

## 1. Objective

Wire the tested Go libraries from PR #1418 (`exceptions`, `telemetry`, `briefing`, `trustladder`, `intake`) into live Go routes, background jobs, and host UI in one cohesive PR:

1. **Exceptions Inbox & Zero-Touch Telemetry on Host Dashboard + `stay_event` emission:**
   - Surface open `agent_exception` items (sorted by severity + deadline, with CSRF-protected Go POST snooze/resolve actions) and a 30-day zero-touch filing rate card on the host dashboard (`go/internal/web/hostweb/`), gracefully hidden when empty so existing dashboard goldens/layouts stay green.
   - Emit zero-PII `stay_event` rows on key Go lifecycle transitions (stay created, filing accepted/rejected, door code issued, exception raised/resolved).
2. **Proactive Morning Brief — Live Daily Job + Host Opt-In Toggle:**
   - Background scheduler (`registerBackground("morning_brief", ...)`, gated behind `UBYHOST_MORNING_BRIEF_ENABLED=1`, bare key in `deploy/lightsail/docker-compose.yml`) that builds each opted-in owner's daily brief and enqueues it into `email_outbox` at most once per owner per Prague calendar day (zero guest PII in logs).
   - Host opt-in toggle + preview page at `/settings/morning-brief` (linked from Settings -> Account, no JS required, `_csrf`, `cs` + `en` i18n, persisted in `settings` table).
3. **Property Trust Ladder — Per-Property Autopilot Level UI + Action Enforcement:**
   - Per-property trust level (`manual` / `assisted` / `autopilot`) persisted in `settings` (`trust_level_apt_<id>`) with `audit` log on change, exposed on the Go Property detail UI (`POST /apartments/{id}/trust-level`, `cs` + `en`, no JS required, `_csrf`).
   - Enforce `trustladder` gates in Havel Copilot & MCP action execution (`go/internal/web/ai/` + `go/internal/mcp/`): irreversible actions always require explicit confirmation unless property trust level permits it, and `Manual` requires explicit confirmation for all mutations.
4. **Booking-Confirmation Email Intake — Live Inbound Route + Host Setup UI:**
   - `POST /intake/booking-email` (authenticated via `UBYHOST_INTAKE_SECRET` HMAC-SHA256 or shared-secret header, bare key in `deploy/lightsail/docker-compose.yml`, dormant 404 when unset) backed by `go/internal/intake/` -> idempotent draft stay (`action_key` + `stay_event`), rejecting unauthenticated/malformed requests with zero PII in logs.
   - Read-only setup card in Settings -> Security (`group_security.tmpl`) when `UBYHOST_INTAKE_SECRET` is configured.

## 2. Context

Hard rules: Go-first (#11), privacy first / zero PII in logs & `stay_event` (#2), light mode + works without JS (#6), never push to `main` (#8), compose env parity (`test_go_compose_env_parity.py`). No new SQL migration (`00032`) needed; uses `00031` (`stay_event`, `action_key`, `domain_outbox`, `agent_exception`) + `settings` + `audit` + `email_outbox`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/exceptions/catalog.go`, `list_unified.go`, `write.go`, `exceptions_test.go` | edit | Add `DeadlineAt`, sort by severity+deadline, emit `stay_event` on Raise/Resolve |
| `go/internal/web/hostweb/exceptions.go`, `exceptions_test.go` | create | `POST /dashboard/exceptions/{id}/{snooze,resolve}` CSRF handlers + tests |
| `go/internal/web/hostweb/dashboard.go`, `dashboard_data.go`, `templates/dashboard.tmpl` | edit | Load & conditionally render open `agent_exception` inbox + 30-day zero-touch card |
| `go/cmd/ubyhost-web/register_web_hostweb_dashboard.go` | edit | Mount `/dashboard/exceptions/{id}/snooze` and `/dashboard/exceptions/{id}/resolve` |
| `go/internal/web/stays/post.go`, `go/internal/actions/mutations.go`, `go/internal/ubyport/submit.go`, `go/internal/doorcodes/issue.go` | edit | Best-effort `telemetry.RecordStayEvent` on stay created, filing accepted/rejected, door code issued |
| `go/internal/briefing/scheduler.go`, `settings_page.go`, `i18n.json`, `templates/morning_brief.tmpl`, `scheduler_test.go` | create | Daily morning brief job, `email_outbox` enqueue (1/owner/Prague day), `/settings/morning-brief` toggle + preview |
| `go/cmd/ubyhost-web/register_morning_brief.go` | create | Register `morning_brief` background task (`UBYHOST_MORNING_BRIEF_ENABLED`) + `/settings/morning-brief` routes |
| `go/internal/web/settings/data.go`, `templates/settings.tmpl` | edit | Show Morning Brief row with opt-in status + link in Settings -> Account |
| `go/internal/trustladder/store.go`, `gate.go`, `store_test.go` | create | `settings` persistence (`trust_level_apt_<id>` + `audit`), `CheckProposalGate` / `CheckStepGate` |
| `go/internal/web/properties/trust_level.go`, `trust_level_test.go` | create | `POST /apartments/{id}/trust-level` CSRF handler + tests |
| `go/internal/web/properties/apartment_detail.go`, `apartmentdetail/apartment_detail.tmpl`, `go/cmd/ubyhost-web/register_web_properties.go` | edit | Render Property Trust Ladder card on property detail + mount POST route |
| `go/internal/web/ai/havel_copilot_exec.go`, `havel_actions.go`, `go/internal/mcp/server.go` | edit | Enforce `trustladder` gate before executing mutations |
| `go/internal/intake/handler.go`, `handler_test.go` | create | `POST /intake/booking-email` (HMAC/secret auth, 404 when unset, idempotent via `action_key`, emits `stay_event`) |
| `go/cmd/ubyhost-web/register_intake.go` | create | Mount `POST /intake/booking-email` |
| `go/internal/web/settings/security.go`, `templates/group_security.tmpl` | edit | Show read-only Booking-Email Intake setup card when `UBYHOST_INTAKE_SECRET` is configured |
| `deploy/lightsail/docker-compose.yml` | edit | Forward bare keys `UBYHOST_MORNING_BRIEF_ENABLED:` and `UBYHOST_INTAKE_SECRET:` |

## 4. Steps

1. Wire Exceptions Inbox (`ListOpenAgentExceptions`, severity+deadline sort, CSRF snooze/resolve POST handlers, conditional dashboard section) + 30-day zero-touch stat + zero-PII `stay_event` emission on stay created, filing accepted/rejected, door code issued, exception raised/resolved.
2. Wire Proactive Morning Brief (`UBYHOST_MORNING_BRIEF_ENABLED` background worker, idempotent 1/owner/Prague day via `email_outbox`, `/settings/morning-brief` opt-in toggle + preview, Settings -> Account link).
3. Wire Property Trust Ladder (`trust_level_apt_<id>` in `settings` + `audit`, `#trust-ladder` card + `POST /apartments/{id}/trust-level`, enforce `trustladder.CheckActionGate` in Havel Copilot & MCP).
4. Wire Booking-Confirmation Email Intake (`POST /intake/booking-email` gated on `UBYHOST_INTAKE_SECRET`, HMAC/secret auth, idempotent draft stay via `action_key` + `stay_event`, Settings -> Security setup card) and add compose env keys.

## 5. Do not touch

- No Python backend feature routes; no new SQL migration (`00032`); never log guest PII or secrets.

## 6. Commands

```bash
cd go && go test ./internal/briefing/... ./internal/trustladder/... ./internal/intake/... ./internal/exceptions/... ./internal/telemetry/... ./internal/actions/... ./internal/web/ai/... ./internal/web/hostweb/... ./internal/web/properties/... ./internal/web/settings/... ./internal/hostweb/layout/... ./internal/schema/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd App && .venv/bin/python -m pytest tests/test_sm_registry.py tests/test_go_compose_env_parity.py tests/test_go_schema_golden.py tests/test_static_versions.py tests/test_layout_lint_browser.py -q -rs --tb=short 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [x] Dashboard renders open `agent_exception` items (sorted by severity + deadline) with working CSRF snooze/resolve POST handlers and 30-day zero-touch card, hidden when empty.
- [x] `stay_event` emitted on stay created, filing accepted/rejected, door code issued, and exception raised/resolved.
- [x] `UBYHOST_MORNING_BRIEF_ENABLED=1` scheduler enqueues idempotent daily brief (once per owner per Prague day) with zero PII in logs; `/settings/morning-brief` toggle + preview works without JS (`cs`+`en`).
- [x] Per-property Trust Ladder (`manual` / `assisted` / `autopilot`) persists in `settings` with `audit` log, renders on property detail, and enforces confirmation gates in Havel Copilot & MCP.
- [x] `POST /intake/booking-email` returns 404 when unset, 401 when unauthenticated, 422 on malformed input, and creates idempotent draft stay via `action_key` + `stay_event`; Settings -> Security shows setup card when configured.
- [x] All Go tests, Python parity tests, `context_lint.py`, and UX gate pass.

## 8. Stop and ask

- Any anchor not found verbatim, or any test failing twice after one fix attempt.

## 9. Report

See `docs/tasks/2119-report.md`.
