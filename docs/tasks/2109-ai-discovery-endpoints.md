# 2109: Phase 3 — AI discovery endpoints (`/llms.txt` and `/.well-known/ubyhost-mcp.json`, Go-only)

Status: review
Depends on: 2108 | Base commit: 686270296 | Branch: cursor/phase3-ai-discovery-and-webhooks-6ff9
Executor: Haiku 5.5 | Fits one session: 20 tool calls, 40k tokens

## 1. Objective

Add two public, zero-PII AI discovery endpoints in pure Go:
1. `GET /llms.txt` — concise, factual plain-text guide to UbyHost, Czech Foreign Police (UbyPort) reporting rules, privacy guarantees, and MCP integration for AI assistants and search crawlers.
2. `GET /.well-known/ubyhost-mcp.json` — machine-readable MCP server discovery manifest pointing clients to `/mcp`, `/settings/mcp`, and the available UbyHost MCP capabilities.

## 2. Context

Hard rules: UbyPort filing correctness (#1 — state accurate § 102 zák. č. 326/1999 Sb. 3-working-day rule), privacy first (#2 — zero PII, no tracking cookies, write "no tracking cookies" never "no cookies"), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Verified route registration pattern (`go/cmd/ubyhost-web/registry.go` — no need to open):
- Any `go/cmd/ubyhost-web/register_*.go` file calls `func init() { registerRoutes(fn) }` where `fn` has signature `func(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool)`.
- `m.wrap(label, handler)` wraps each `http.Handler` for Prometheus route metrics.
- `go/internal/mcp` exports `ServerName = "ubyhost-mcp"`, `ServerVersion`, `ProtocolVersion = "2025-03-26"`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/mcp/discovery.go` | create | `LLMsTxtHandler(publicBase string) http.HandlerFunc` and `WellKnownMCPHandler(publicBase string) http.HandlerFunc` |
| `go/internal/mcp/discovery_test.go` | create | Unit tests for `GET /llms.txt` and `GET /.well-known/ubyhost-mcp.json` (status 200, content types, cache headers, key fields, zero PII) |
| `go/cmd/ubyhost-web/register_web_ai_discovery.go` | create | Register `GET /llms.txt` and `GET /.well-known/ubyhost-mcp.json` via `registerRoutes` using `os.Getenv("UBYHOST_PUBLIC_BASE_URL")` (default `"https://ubyhost.com"`) |

No other file may change.

## 4. Steps

1. **Create `go/internal/mcp/discovery.go` and `go/internal/mcp/discovery_test.go`.**
   - `normalizePublicBase(raw string) string`: trim spaces and trailing `/`; if empty, return `"https://ubyhost.com"`.
   - `LLMsTxtHandler(publicBase string) http.HandlerFunc`:
     - Sets `Content-Type: text/plain; charset=utf-8` and `Cache-Control: public, max-age=3600`.
     - Returns concise plain-text markdown covering:
       - `# UbyHost` — Czech short-term rental compliance & operations platform (online guest registration, UbyPort Foreign Police reporting, domovní kniha, municipal stay fees, invoices, cleaning, iCal sync, TTLock door codes, Leon guest guide, Havel AI copilot).
       - Czech statutory rule: foreign nationals (including EU/Slovak citizens) must be reported to Czech Foreign Police (UbyPort) within 3 working days of arrival (§ 102 zák. č. 326/1999 Sb.); Czech citizens are recorded in the municipal stay-fee book only.
       - Privacy: no tracking cookies, EU hosting, encrypted document numbers, zero guest PII in AI prompts or MCP responses.
       - Links using normalized `base`: `<base>/`, `<base>/guide`, `<base>/privacy`, `<base>/legal`, `<base>/.well-known/ubyhost-mcp.json`, `<base>/mcp`.
   - `WellKnownMCPHandler(publicBase string) http.HandlerFunc`:
     - Sets `Content-Type: application/json; charset=utf-8` and `Cache-Control: public, max-age=3600`.
     - Encodes JSON with keys: `name` (`ServerName`), `version` (`ServerVersion`), `protocol_version` (`ProtocolVersion`), `transport` (`"streamable-http"`), `endpoint` (`base + "/mcp"`), `auth` (`{"type":"bearer","token_management_url": base + "/settings/mcp"}`), `docs_url` (`base + "/llms.txt"`), `public_compliance_tools` (`["calculate_ubyport_deadline", "check_reporting_duty"]`), `safety` (`"Read tools run immediately; write actions require explicit host confirmation; UbyPort police filing, account deletion, security changes, and raw passport numbers are hard-blocked."`).
   - Write unit tests in `discovery_test.go` verifying status 200, headers, `"no tracking cookies"`, `"3 working days"`, JSON schema fields, and default base URL fallback.
2. **Create `go/cmd/ubyhost-web/register_web_ai_discovery.go`.**
   - In `init()`, call `registerRoutes(registerWebAIDiscovery)`.
   - Register `GET /llms.txt` and `GET /.well-known/ubyhost-mcp.json` wrapped with `m.wrap(...)`, reading `os.Getenv("UBYHOST_PUBLIC_BASE_URL")` (already in `docker-compose.yml`).
   - Run all §6 commands and commit: `2109 step 1`.

## 5. Do not touch

- No Python edits, no Caddyfile edits, no `docker-compose.yml` edits, no new `UBYHOST_*` env vars.

## 6. Commands

```bash
cd go && gofmt -l internal/mcp/ cmd/ubyhost-web/register_web_ai_discovery.go && go vet ./... && go build ./...
cd go && go test -count=1 ./internal/mcp/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd App && .venv/bin/python -m pytest tests/test_go_compose_env_parity.py -q --tb=short 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -15
```

## 7. Acceptance criteria

- [ ] `GET /llms.txt` returns 200 `text/plain` with accurate Czech UbyPort rules, privacy note ("no tracking cookies"), and MCP links.
- [ ] `GET /.well-known/ubyhost-mcp.json` returns 200 `application/json` with valid discovery metadata.
- [ ] All §6 commands pass with 0 errors.

## 8. Stop and ask

- Any test fails twice after one fix attempt.
- Reached 20 tool calls or ~40k tokens.

## 9. Report

Write `docs/tasks/2109-report.md` (<= 400 tokens), set `Status: review`, and commit (`2109 report`).
