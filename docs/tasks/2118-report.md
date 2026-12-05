# 2117 Report: Promote Migration 00031, Persistent Outbox Webhook Delivery, Host Webhooks UI, and `close_leon_loop` MCP Prompt

Status: review

## Files changed
- `App/migrations_pg/00031_agentic_spine.sql` (new) — promoted from `docs/plans/agentic-spine-00031.sql` (`stay_event`, `action_key`, `domain_outbox`, `agent_exception`).
- `App/tests/test_db_postgres.py` — updated Postgres table-count assertions (`actual_tables == 84`, `extra_tables == 14`, `tables=84`).
- `App/tests/test_sm_registry.py` — added `agent_exception.state` and `domain_outbox.state` to `EXEMPT`.
- `deploy/lightsail/docker-compose.yml` — forwarded bare key `AGENT_RUNTIME_ENABLED:` in `ubyhost-go` environment.
- `go/internal/webhooks/webhooks.go` — hardened `Deliver` default transport with DNS-resolving SSRF-safe `DialContext` and RFC 6598 CGNAT (`100.64.0.0/10`) blocking.
- `go/internal/webhooks/store.go` (new) — `WebhookRecord`, `MatchesEvent`, `Store`, `PGStore` (settings key `webhooks_owner_<id>`, `FOR UPDATE` tx, Fernet-encrypted secret via `secure.LoadDataKeys`, `audit` rows on create/delete, max 10/owner), and `DeliverForOwner`.
- `go/internal/webhooks/settings_page.go`, `i18n.json` (`cs`, `en`), `templates/webhooks_settings.tmpl` (new) — `GET`/`POST /settings/webhooks` (`create`, `test`, `delete`), CSRF + login, secret shown once with `copy_button`, works without JS.
- `go/cmd/ubyhost-web/register_web_webhooks.go` (new) — registers `GET`/`POST /settings/webhooks`.
- `go/internal/web/settings/templates/group_security.tmpl` — added `#settings-webhooks` row linking to `/settings/webhooks` next to `#settings-mcp`.
- `go/internal/agentruntime/outbox.go`, `go/cmd/ubyhost-web/register_agent_runtime.go` — added `Router.DeliverWebhook` for all domain events and wired it to `webhooks.DeliverForOwner` (retries bounded by `MaxOutboxAttempts` in `MarkFailed`).
- `go/internal/mcp/server.go`, `go/internal/mcp/server_test.go` — added and tested `close_leon_loop` prompt in `prompts/list` and `prompts/get`.
- `go/internal/webhooks/webhooks_test.go`, `go/internal/agentruntime/runtime_test.go` — added unit tests for SSRF dial block, `MatchesEvent`, `DeliverForOwner`, handler login/CSRF gates, and outbox `DeliverWebhook` dispatch.

## Verification commands (against local Postgres 16)
- `cd go && UBYHOST_TEST_DATABASE_URL=... go test ./internal/webhooks/... ./internal/agentruntime/... ./internal/mcp/... ./internal/web/settings/... ./cmd/ubyhost-web/... ./internal/exceptions/... ./internal/telemetry/...` -> all `ok`
- `cd App && UBYHOST_TEST_DATABASE_URL=... .venv/bin/python -m pytest tests/test_db_postgres.py -k "status or apply" -q --tb=short` -> `2 passed`
- `cd App && .venv/bin/python -m pytest tests/test_sm_registry.py tests/test_go_compose_env_parity.py -q --tb=short` -> `6 passed`
- `python3 scripts/context_lint.py` -> `context lint: OK`

## Acceptance criteria (§7)
- [x] `App/migrations_pg/00031_agentic_spine.sql` promoted and verified against Postgres 16 (`tables=84`, idempotent).
- [x] `test_sm_registry.py` and `test_go_compose_env_parity.py` pass.
- [x] `GET`/`POST /settings/webhooks` (`create`, `test`, `delete`) works with CSRF + login + encrypted secret at rest, linked from Settings -> Security.
- [x] `webhooks.Deliver` blocks private/loopback/link-local/CGNAT IPs at DNS/dial time and rejects PII payload keys.
- [x] `agentruntime.Router.Route` dispatches all domain events to `DeliverWebhook`, wired in `register_agent_runtime.go` (bounded by `MaxOutboxAttempts`).
- [x] `close_leon_loop` MCP prompt listed and retrievable via `prompts/list` and `prompts/get`.
- [x] All §6 commands pass cleanly.

## Owner steps
- Enable `AGENT_RUNTIME_ENABLED=1` in Lightsail `.env` when ready to turn on persistent outbox draining after deploy.
