# Test map

Run Go unit/integration tests from `go/`: `go test <pkg> -count=1 2>&1 | tail -30` (DB tests read `UBYHOST_TEST_DATABASE_URL`). Full suite runs in CI.

| Changed | Run |
|---|---|
| Any Go package (`go/...`) | `cd go && gofmt -l . && go vet ./... && go test ./internal/<pkg>/... -count=1 2>&1 \| tail -30` |
| Web server wiring (`go/cmd/ubyhost-web/...`) | `cd go && go test ./cmd/ubyhost-web/... -count=1 2>&1 \| tail -30` |
| Filing, UbyPort, claim | `cd go && go test ./internal/{ubyport,calendar,mail,hostweb}/... -count=1 2>&1 \| tail -30` |
| Host or guest UI, templates, `static/` | `PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py tests/test_phase3_guide_layout_browser.py -q -rs` (0 skipped) |
| Passkeys client JS (`static/passkeys.js`) | `node --test tests/test_passkeys_client.cjs` |
| Database migrations (`migrations_pg/`) | `cd go && go test ./internal/schema/... -count=1` and `python3 scripts/migration_guard.py origin/main` |
| Deploy scripts, Caddyfile, compose | `shellcheck -S error deploy/lightsail/scripts/*.sh scripts/*.sh`; CI job `caddy` checks both Caddyfiles |
| Merge guard (`scripts/merge-guard-lib.sh`) | `bash scripts/test_merge_guard_lib.sh` |
| Observability (`go/internal/obs/`, `deploy/lightsail/monitoring/`) | `cd go && go test ./internal/obs/... -count=1 2>&1 \| tail -30` |
| PMS / Channex (`go/internal/pms/`, `go/internal/web/inbox/`, `go/internal/web/pmsweb/`, `register_pms.go`) | `cd go && go test ./internal/pms/... ./internal/web/inbox/... ./internal/web/pmsweb/... -count=1 2>&1 \| tail -30` |
| UbyPort UNL export (`go/internal/ubyport/unl.go`, `go/internal/web/exports/unl.go`) | `cd go && go test ./internal/ubyport/... ./internal/web/exports/... -run 'UNL|Unl' -count=1 2>&1 \| tail -30` |
| Lead headcount audit + permanent mail outbox (`go/internal/web/guest/party.go`, `go/internal/mail/outbox_*.go`) | `cd go && go test ./internal/web/guest/... ./internal/mail/... -run 'Headcount|MissingStay|Permanent' -count=1 2>&1 \| tail -30` |
| Property access code reveal (`go/internal/web/ai/guide_access.go`) | `cd go && go test ./internal/web/ai/... -run 'Access|reveal' -count=1 2>&1 \| tail -30` |
| Context docs (`AGENTS.md`, `docs/context/`, `docs/tasks/`) | `python3 scripts/context_lint.py` |
