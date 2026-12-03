# 2109 report

Status: review

## Files changed
- `go/internal/mcp/discovery.go` (new): `LLMsTxtHandler`, `WellKnownMCPHandler`, `normalizePublicBase`
- `go/internal/mcp/discovery_test.go` (new): handler, header, JSON-key and default-base tests
- `go/cmd/ubyhost-web/register_web_ai_discovery.go` (new): registers `GET /llms.txt` and `GET /.well-known/ubyhost-mcp.json`
- `docs/tasks/2109-ai-discovery-endpoints.md`: Status set to `review`
- `docs/tasks/2109-report.md` (new): this report

Commits: `2109 step 1`, `2109 report`. Not pushed.

## §6 commands (last lines)
- `gofmt -l` / `go vet ./...` / `go build ./...`: clean, BUILD_OK
- `go test ./internal/mcp/... ./cmd/ubyhost-web/...`: `ok` for both packages
- `App/.venv/bin/python -m pytest tests/test_go_compose_env_parity.py`: 3 passed in 0.17s
- `python3 scripts/context_lint.py`: context lint OK (existing WARN lines only, not from this change)

## §7 acceptance
- [x] `/llms.txt` 200 text/plain, "3 working days", "no tracking cookies", MCP links (unit test)
- [x] `/.well-known/ubyhost-mcp.json` 200 application/json with required keys (unit test)
- [x] §6 commands pass with 0 errors

## Deviations
- First `go test` run failed on a case mismatch ("No tracking cookies" vs required phrase). Fixed once to "The site uses no tracking cookies." and reran; all green.
- Module path used in imports was taken from existing test output (`github.com/jsfpechar-ops/jsfpecharoperations/go/...`).

## Questions
- None.

## Owner steps left
- Review and open the PR from `cursor/phase3-ai-discovery-and-webhooks-6ff9`.
