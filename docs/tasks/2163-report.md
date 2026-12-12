# 2163 Report — TTLock per-property custom early/late hours (0–6 h)

Status: review

## Commits (executed by Haiku 5.5, verified by orchestrator)
- `913715ec4` Step 1: `migrations_pg/00044_apartment_door_code_early_late_hours.sql`, `go/internal/schema/expected_schema.json`, `go/internal/schema/testdata/goose_statements_golden.json`
- `f39a75aed` Step 2: `go/internal/ttlock/api.go`, `go/internal/ttlock/stay_window_asymmetric_test.go`
- `b333a024c` Step 3: `go/internal/doorcodes/{helpers,view,issue,reconcile,lifecycle_cancel}.go`, `buffer_choice_test.go`
- `decbe0f53` Step 4: `go/internal/web/properties/{apartment_detail_data,apartment_detail,apartment_update,apartment_detail_test}.go`
- `cfdeb66e8` Step 5: `go/internal/web/properties/apartmentdetail/{apartment_detail.tmpl,i18n.json,i18n_keys.txt}`, `static/host.js`, `go/internal/web/properties/door_code_buffer_test.go`
- `d9890b712` Step 6: `go/internal/web/ai/{havel_copilot_tools,havel_copilot_exec,havel_copilot_exec_test}.go`

## Verification
- `cd go && gofmt -l . && go vet ./... && go test ./internal/schema/... ./internal/ttlock/... ./internal/doorcodes/... ./internal/web/properties/... ./internal/web/ai/... -count=1`: all packages `ok`
- `python3 scripts/migration_guard.py origin/main`: `migration guard: OK`
- `node --check static/host.js`: clean
- `python3 scripts/context_lint.py`: `context lint: OK`

## Notes / CI verification
- Local VM has no Postgres instance; PG-backed tests (`schema`, `doorcodes`, `properties`, `web/ai`) and the browser layout lint (`test_go_pages_layout_lint_browser.py`) run in CI on PR #1585.
- Backfill in `00044` runs unconditionally (`UPDATE apartment SET door_code_early_hours = COALESCE(door_code_buffer_hours, 1), door_code_late_hours = COALESCE(door_code_buffer_hours, 1)`) so properties with legacy `door_code_buffer_hours = 0` preserve exact `0`/`0` times despite `DEFAULT 1`.
