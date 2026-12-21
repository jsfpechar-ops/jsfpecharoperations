# Test map

Run Go unit/integration tests from `go/`: `go test <pkg> -count=1 2>&1 | tail -30` (DB tests read `UBYHOST_TEST_DATABASE_URL`). Full suite runs in CI.

| Changed | Run |
|---|---|
| Any Go package (`go/...`) | `cd go && gofmt -l . && go vet ./... && go test ./internal/<pkg>/... -count=1 2>&1 \| tail -30` |
| Web server wiring (`go/cmd/ubyhost-web/...`) | `cd go && go test ./cmd/ubyhost-web/... -count=1 2>&1 \| tail -30` |
| Filing, UbyPort, claim | `cd go && go test ./internal/{ubyport,calendar,mail,hostweb}/... -count=1 2>&1 \| tail -30` |
| Stay UNL export (`ubyport.unl`) | `cd go && go test ./internal/web/exports/... ./internal/ubyport/... -run 'UNL|BuildUNL' -count=1 2>&1 \| tail -30` |
| Fernet key rotation (`reencrypt-data-key`) | `cd go && go test ./internal/ops/... -run Reencrypt -count=1 2>&1 \| tail -30` |
| Host or guest UI, templates, `static/` | `PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py tests/test_phase3_guide_layout_browser.py -q -rs` (0 skipped) |
| Passkeys client JS (`static/passkeys.js`) | `node --test tests/test_passkeys_client.cjs` |
| Database migrations (`migrations_pg/`) | `cd go && go test ./internal/schema/... -count=1` and `python3 scripts/migration_guard.py origin/main` |
| Deploy scripts, Caddyfile, compose | `shellcheck -S error deploy/lightsail/scripts/*.sh scripts/*.sh`; CI job `caddy` checks both Caddyfiles |
| Merge guard (`scripts/merge-guard-lib.sh`) | `bash scripts/test_merge_guard_lib.sh` |
| Observability (`go/internal/obs/`, `deploy/lightsail/monitoring/`) | `cd go && go test ./internal/obs/... -count=1 2>&1 \| tail -30` |
| PMS / Channex (`go/internal/pms/`, `go/internal/web/inbox/`, `go/internal/web/pmsweb/`, `register_pms.go`) | `cd go && go test ./internal/pms/... ./internal/web/inbox/... ./internal/web/pmsweb/... -count=1 2>&1 \| tail -30` |
| Context docs (`AGENTS.md`, `docs/context/`, `docs/tasks/`) | `python3 scripts/context_lint.py` |
