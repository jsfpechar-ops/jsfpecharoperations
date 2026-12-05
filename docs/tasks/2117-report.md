# 2117 report (executor session 2)

Status: blocked (UX gate not yet run; see Left)

## Done (steps 2, 3b, 5, 6, 7 of brief; steps 1, 3a, 4 were already committed)

Files changed:
- `go/internal/webhooks/webhooks.go`: `Deliver` with nil client uses `newSafeTransport()`; dial resolves via `net.DefaultResolver.LookupIPAddr`, rejects if any IP is blocked or none returned, dials first validated IP.
- `go/internal/webhooks/store.go` (new): `WebhookRecord`, `MatchesEvent`, `Store`, `PGStore` (settings key `webhooks_owner_<id>`, `FOR UPDATE` tx, audit `webhook_created`/`webhook_deleted`, max 10 per owner, encrypted secret via `secure.LoadDataKeys`), `DeliverForOwner`.
- `go/internal/webhooks/settings_page.go`, `i18n.json` (cs, en), `templates/webhooks_settings.tmpl` (new): `GET` and `POST /settings/webhooks` with `create`, `test`, `delete`; CSRF + login; secret rendered once with `copy_button`.
- `go/cmd/ubyhost-web/register_web_webhooks.go` (new), `register_agent_runtime.go` (wires `Router.DeliverWebhook` to `DeliverForOwner`).
- `go/internal/web/settings/templates/group_security.tmpl`: `#settings-webhooks` row after `#settings-mcp`.
- Tests: `webhooks_test.go` (MatchesEvent, normalizeEvents, SSRF dial block, DeliverForOwner fan-out with recorded status, login+CSRF handler gate, PII reject), `runtime_test.go` (Route dispatches all events to DeliverWebhook), `mcp/server_test.go` (close_leon_loop list and get).

## Command tails (DB: local Postgres 16, `UBYHOST_TEST_DATABASE_URL` set)

- Go: `ok` webhooks, agentruntime, mcp, web/settings, cmd/ubyhost-web. gofmt clean.
- Python: `6 passed, 1 warning` (test_sm_registry, test_go_compose_env_parity).
- `context_lint.py`: `context lint: OK` (WARN lines are pre-existing).

## Deviations

- Secret-shown-once and "never shown again" are not covered by an automated test. The handler test only covers the login and CSRF gate.
- `PGStore` has no DB round-trip test (Add, Delete, RecordDelivery, encryption).
- Czech and English only; the `vi` catalog entry used by MCP is not added.

## Left

- Browser and geometry tests for `/settings/webhooks` and Settings -> Security (`test_layout_lint_browser.py`, 0 skipped).
- 390 px screenshots of both pages, and the PR UX notes (brief section 2, UX gate).
- PGStore round-trip test.
- Brief status stays `blocked` until the above is done.

## Questions

- A failing webhook target makes `Route` return an error, so the outbox event is retried. A permanently failing target therefore retries indefinitely. Confirm whether that is the intended behaviour.

## Owner steps

- None before merge. After merge, set `UBYHOST_DATA_KEYS` (or the secret key) on the server, or `/settings/webhooks` create will fail with "secret storage not configured".
