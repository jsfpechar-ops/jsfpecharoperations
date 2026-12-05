# 2117: Promote Migration 00031, Persistent Outbox Webhook Delivery, Host Webhooks UI, and `close_leon_loop` MCP Prompt

Status: blocked
Depends on: none | Base commit: 95b7962bc | Branch: cursor/2117-migration-00031-outbox-webhooks-ui-9332
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

1. Promote `docs/plans/agentic-spine-00031.sql` (`stay_event`, `action_key`, `domain_outbox`, `agent_exception`) to `App/migrations_pg/00031_agentic_spine.sql` and update Postgres table-count (`test_db_postgres.py`) and state-machine registry (`test_sm_registry.py`) parity assertions.
2. Forward `AGENT_RUNTIME_ENABLED` in `deploy/lightsail/docker-compose.yml` (`ubyhost-go` service) and verify `test_go_compose_env_parity.py`.
3. Add a Go host UI at `/settings/webhooks` (linked from Settings -> Security next to MCP) allowing hosts to add, test, and delete signed SSRF-safe outbound webhooks backed by `go/internal/webhooks`, with signing secrets encrypted at rest via `secure.LoadDataKeys` and persisted in `settings` (`webhooks_owner_<ownerID>`).
4. Harden `webhooks.Deliver` against DNS-rebinding SSRF (custom `DialContext` blocking private/loopback/link-local IPs) and wire `domain_outbox` worker delivery into `go/internal/agentruntime` (`Router.DeliverWebhook` + `register_agent_runtime.go`).
5. Add the deferred `close_leon_loop` prompt to `go/internal/mcp/server.go` and test it in `go/internal/mcp/server_test.go`.

## 2. Context

Hard rules: Go-first (#11), privacy first / zero PII in webhook payloads (#2), light mode + works without JS (#6), never push to `main` (#8), state-machine registry parity (#5).

Exact anchors (verify before editing):
- `docs/plans/agentic-spine-00031.sql`: `-- +goose Up`
- `App/tests/test_db_postgres.py:260-261`: `assert status["expected_tables"] == 70 and status["actual_tables"] == 80` and `extra_tables"] == 10`
- `App/tests/test_db_postgres.py:354`: `assert "version=45" in apply.stdout and "tables=80" in apply.stdout`
- `App/tests/test_sm_registry.py:36`: `"havel_action_proposal.status":`
- `deploy/lightsail/docker-compose.yml:238`: `UBYHOST_MCP_ENABLED:`
- `go/internal/web/settings/templates/group_security.tmpl:64-73`: `<div class="settings-action-list" id="settings-mcp">`
- `go/internal/mcp/server.go:315`: `Name:        "triage_exceptions",`
- `go/internal/agentruntime/outbox.go:237`: `type Router struct {`
- `go/cmd/ubyhost-web/register_agent_runtime.go:27`: `w := &agentruntime.Worker{Pool: pool}`

## 3. Files

| Path | Action | What |
|---|---|---|
| `App/migrations_pg/00031_agentic_spine.sql` | create | Promoted migration from `docs/plans/agentic-spine-00031.sql` (`stay_event`, `action_key`, `domain_outbox`, `agent_exception`) |
| `App/tests/test_db_postgres.py` | edit | Update `actual_tables` `80->84`, `extra_tables` `10->14`, `tables=80->tables=84` |
| `App/tests/test_sm_registry.py` | edit | Add `agent_exception.state` and `domain_outbox.state` to `EXEMPT` |
| `deploy/lightsail/docker-compose.yml` | edit | Forward bare key `AGENT_RUNTIME_ENABLED:` in `ubyhost-go` environment |
| `go/internal/webhooks/webhooks.go` | edit | Add DNS-resolving SSRF-safe `DialContext` on default `http.Client` in `Deliver` |
| `go/internal/webhooks/store.go` | create | `WebhookRecord`, `Store`, `PGStore` (persisted in `settings` key `webhooks_owner_<id>`, secrets encrypted via `secure.LoadDataKeys` `EncryptField`/`DecryptField`, audit log on create/delete, max 10/owner) |
| `go/internal/webhooks/settings_page.go` | create | `SettingsDeps`, `SettingsPageHandler` (`GET /settings/webhooks`), `SettingsActionHandler` (`POST /settings/webhooks` for `create`/`test`/`delete`, CSRF + login, shows new secret once) |
| `go/internal/webhooks/i18n.json` | create | Czech (`cs`) and English (`en`) strings for `/settings/webhooks` |
| `go/internal/webhooks/templates/webhooks_settings.tmpl` | create | Light-mode, no-JS-capable Go host UI template matching `mcp_settings.tmpl` |
| `go/internal/webhooks/webhooks_test.go` | edit | Tests for SSRF DialContext, `Store` CRUD/encryption, and `/settings/webhooks` handlers |
| `go/cmd/ubyhost-web/register_web_webhooks.go` | create | Register `GET /settings/webhooks` and `POST /settings/webhooks` |
| `go/internal/web/settings/templates/group_security.tmpl` | edit | Add Webhooks row linking to `/settings/webhooks` next to MCP |
| `go/internal/agentruntime/outbox.go` | edit | Add `DeliverWebhook func(ctx context.Context, ev Event, now time.Time) error` on `Router` and call it in `Route` for all domain events |
| `go/internal/agentruntime/runtime_test.go` | edit | Test `Router.Route` dispatches events to `DeliverWebhook` |
| `go/cmd/ubyhost-web/register_agent_runtime.go` | edit | Wire `Worker.Router.DeliverWebhook` to `webhooks.PGStore` + `webhooks.Deliver` |
| `go/internal/mcp/server.go` | edit | Add `close_leon_loop` prompt to `listPrompts()` and `getPrompt()` |
| `go/internal/mcp/server_test.go` | edit | Test `close_leon_loop` in `prompts/list` and `prompts/get` |

## 4. Steps

1. **Promote migration 00031 & update Python parity tests.**
   - Create `App/migrations_pg/00031_agentic_spine.sql` with the exact SQL from `docs/plans/agentic-spine-00031.sql` (update the top comment to remove "Draft migration ready to promote").
   - In `App/tests/test_db_postgres.py`, update lines 260, 261, 354 (`actual_tables == 84`, `extra_tables == 14`, `tables=84`).
   - In `App/tests/test_sm_registry.py`, add alphabetical `EXEMPT` entries for `"agent_exception.state"` and `"domain_outbox.state"`.
   - In `deploy/lightsail/docker-compose.yml`, add bare key `AGENT_RUNTIME_ENABLED:` to `ubyhost-go` `environment:` block.
2. **Harden `go/internal/webhooks` + add Store & `/settings/webhooks` UI.**
   - In `go/internal/webhooks/webhooks.go`, add an SSRF-safe `DialContext` on the default `http.Client` in `Deliver` that resolves host IPs via `net.DefaultResolver.LookupIPAddr`, rejects any IP matching `isBlockedIP(ip)`, and dials only a validated IP.
   - Create `go/internal/webhooks/store.go`:
     - `WebhookRecord{ID, URL, SecretEnc, SecretPrefix, Events []string, Enabled bool, CreatedAt, LastStatus int, LastError string, LastDeliveredAt string}`.
     - `NewRawSecret()` generates `whsec_<32-byte-base64url>` and prefix (first 14 chars).
     - `PGStore{Pool *pgxpool.Pool, Getenv func(string) string}` implementing `Store` (`List`, `Add`, `Delete`, `RecordDelivery`, `DecryptSecret`), storing JSON array in `settings` under `webhooks_owner_<ownerID>`, encrypting `SecretEnc` with `secure.LoadDataKeys(s.Getenv)` (`EncryptField`/`DecryptField`), validating `ValidateTargetURL(url)`, capping at 10 per owner, and writing `audit` rows (`webhook_created`, `webhook_deleted`).
   - Create `go/internal/webhooks/i18n.json`, `go/internal/webhooks/templates/webhooks_settings.tmpl`, and `go/internal/webhooks/settings_page.go` mirroring `go/internal/mcp/settings_page.go` (`layout.MustParse`, `hostweb.Login`, `hostweb.CSRF`, `layout.Render`, `Nav: "settings"`, `BodyKind: "settings"`, `V2: true`). Support `GET /settings/webhooks` and `POST /settings/webhooks` (`action=create|test|delete`). Show new signing secret ONCE on create with `copy_button`.
   - Create `go/cmd/ubyhost-web/register_web_webhooks.go` mounting `GET /settings/webhooks` and `POST /settings/webhooks`.
   - In `go/internal/web/settings/templates/group_security.tmpl`, add a clean `.settings-action-list` (`id="settings-webhooks"`) linking to `/settings/webhooks` right after `#settings-mcp`.
3. **Wire `domain_outbox` webhook delivery into `go/internal/agentruntime`.**
   - In `go/internal/agentruntime/outbox.go`, add `DeliverWebhook func(ctx context.Context, ev Event, now time.Time) error` to `Router`. In `Route`, run exception raising for the 3 exception event types as before, AND then (for every event, including non-exception events like `stay.updated`, `cleaning.created`, etc.) if `r.DeliverWebhook != nil`, call `r.DeliverWebhook(ctx, ev, now)`.
   - In `go/cmd/ubyhost-web/register_agent_runtime.go`, wire `w.Router.DeliverWebhook` to load the owner's enabled webhooks from `webhooks.PGStore{Pool: pool, Getenv: os.Getenv}`, match `ev.EventType` (empty or `"*"` matches all), decrypt the secret, build `webhooks.EventPayload` (passing `webhooks.ValidatePayload`), and call `webhooks.Deliver` + `RecordDelivery`.
4. **Add `close_leon_loop` MCP prompt.**
   - In `go/internal/mcp/server.go`, add `close_leon_loop` to `listPrompts()` (description: close the Leon self-learning loop by reviewing unanswered guest questions and drafting property guide cards; optional `property_id` argument) and `getPrompt()`.
5. **Add/update tests & run §6 commands.**
   - Update `go/internal/webhooks/webhooks_test.go`, `go/internal/agentruntime/runtime_test.go`, and `go/internal/mcp/server_test.go`.

## 5. Do not touch

- No Python backend feature routes; only the two Python parity tests (`test_db_postgres.py`, `test_sm_registry.py`).
- Never log or persist plaintext webhook signing secrets.

## 6. Commands

```bash
cd go && go test ./internal/webhooks/... ./internal/agentruntime/... ./internal/mcp/... ./internal/web/settings/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd App && .venv/bin/python -m pytest tests/test_sm_registry.py tests/test_go_compose_env_parity.py -q --tb=short 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `App/migrations_pg/00031_agentic_spine.sql` exists and matches `docs/plans/agentic-spine-00031.sql`.
- [ ] `test_sm_registry.py` and `test_go_compose_env_parity.py` pass.
- [ ] `GET /settings/webhooks` and `POST /settings/webhooks` (`create`, `test`, `delete`) work with CSRF + login + encrypted secret at rest, and Settings -> Security links to `/settings/webhooks`.
- [ ] `webhooks.Deliver` blocks private/loopback/link-local IPs at DNS/dial time and rejects PII payload keys.
- [ ] `agentruntime.Router.Route` dispatches domain events to `DeliverWebhook`, wired in `register_agent_runtime.go`.
- [ ] `close_leon_loop` MCP prompt is listed and retrievable via `prompts/list` and `prompts/get`.
- [ ] All §6 commands pass cleanly.

## 8. Stop and ask

- Any anchor not found verbatim in §2.
- Any test fails twice after one fix attempt.
- Token or tool-call checkpoint reached (commit current step, set `Status: blocked`).

## 9. Report

Write `docs/tasks/2117-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations, owner steps. Set `Status: review`.
