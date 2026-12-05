# 2119 Report: Agentic Spine Wiring (Exceptions Inbox, Morning Brief, Trust Ladder, Booking-Email Intake)

## Summary
Wired the tested Go libraries (`exceptions`, `telemetry`, `briefing`, `trustladder`, `intake`) into live Go routes, background jobs, and host UI in one branch (`cursor/2119-agentic-wiring-ac46`). Zero new SQL migrations (`00031` + `settings` + `audit` + `email_outbox` used); zero Python backend feature changes.

## Files changed
- **Exceptions Inbox & Zero-Touch Telemetry**:
  - `go/internal/exceptions/{catalog,list_unified,write,exceptions_test}.go`: added `DeadlineAt`, severity+deadline urgency sorting, `ListOpenAgentExceptions`, and `stay_event` emission on `Raise` / `Resolve`.
  - `go/internal/web/hostweb/{exceptions,exceptions_test,dashboard_data}.go`, `templates/dashboard.tmpl`, `go/cmd/ubyhost-web/register_web_hostweb_dashboard.go`: CSRF-protected `POST /dashboard/exceptions/{id}/{snooze,resolve}`, conditional `#agent-exceptions` inbox and 30-day zero-touch stat on host dashboard (hidden when empty).
  - `go/internal/web/stays/post.go`, `go/internal/actions/actions.go`, `go/internal/ubyport/submit.go`, `go/internal/doorcodes/issue.go`: best-effort zero-PII `stay_event` emission on stay created, filing accepted/rejected, and door code issued.
- **Proactive Morning Brief**:
  - `go/internal/briefing/{scheduler,settings_page,scheduler_test}.go`, `i18n.json`, `templates/morning_brief.tmpl`, `go/cmd/ubyhost-web/register_morning_brief.go`: `UBYHOST_MORNING_BRIEF_ENABLED` background worker (idempotent once/owner/Prague day via `email_outbox`, zero guest PII in logs), `GET/POST /settings/morning-brief` (`cs`+`en`, no JS, `_csrf`, `audit` row).
  - `go/internal/web/settings/{data.go,templates/settings.tmpl}`: Morning brief status row + link in Settings -> Account.
- **Property Trust Ladder**:
  - `go/internal/trustladder/{store,gate,store_test,ladder}.go`: `trust_level_apt_<id>` persistence in `settings` + `audit` (`apartment=<id> level=<x>`), `CheckActionGate` enforcing Manual/Assisted/Autopilot & irreversible confirmation rules.
  - `go/internal/web/properties/{trust_level,trust_level_test,apartment_detail}.go`, `apartmentdetail/apartment_detail.tmpl`, `go/cmd/ubyhost-web/register_web_properties.go`: `#trust-ladder` card + `POST /apartments/{id}/trust-level` (`cs`+`en`, no JS, `_csrf`).
  - `go/internal/web/ai/{havel_copilot_exec,havel_actions}.go`, `go/internal/mcp/server.go`: enforce `trustladder.CheckActionGate` on Havel Copilot, Havel quick actions, and MCP `confirm_action_plan`.
- **Booking-Confirmation Email Intake**:
  - `go/internal/intake/{handler,handler_test}.go`, `go/cmd/ubyhost-web/register_intake.go`: `POST /intake/booking-email` (dormant 404 when `UBYHOST_INTAKE_SECRET` unset; constant-time HMAC-SHA256 / shared-secret auth; 413 >256 KiB; 422 on unparseable email; idempotent draft stay via `action_key` + `stay_event`; zero PII in logs).
  - `go/internal/web/settings/{security.go,templates/group_security.tmpl}`: read-only setup card in Settings -> Security when configured.
- **Compose env parity**: `deploy/lightsail/docker-compose.yml` forwards bare keys `UBYHOST_INTAKE_SECRET:` and `UBYHOST_MORNING_BRIEF_ENABLED:`.

## Verification
- All 19 Go packages (`briefing`, `trustladder`, `intake`, `exceptions`, `telemetry`, `actions`, `web/ai`, `web/hostweb`, `web/properties`, `web/settings`, `hostweb/layout`, `schema`, `cmd/ubyhost-web`, `mcp`, `ubyport`, `doorcodes/...`, `web/stays`) pass against PostgreSQL 16.
- Python parity tests (`test_sm_registry.py`, `test_go_compose_env_parity.py`, `test_go_schema_golden.py`, `test_static_versions.py`, `test_db_postgres.py -k "status or apply"`) pass.
- `python3 scripts/context_lint.py` passes.

## Owner steps
1. Review and merge PR.
2. Optionally set `UBYHOST_MORNING_BRIEF_ENABLED=1` and/or `UBYHOST_INTAKE_SECRET=<random-secret>` in Lightsail `.env` when ready to enable those features.
