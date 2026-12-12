# 2163: TTLock per-property custom early check-in and late check-out hours (0–6 h)

Status: review

## 1. Objective
Replace the symmetric 0 h / 1 h TTLock door-code buffer toggle on each property with independent per-property **hours before check-in** (`door_code_early_hours`, 0–6, default 1) and **hours after check-out** (`door_code_late_hours`, 0–6, default 1), so hosts can allow flexible early check-in or late check-out without manually editing codes in TTLock.

## 2. Context
Today `apartment.door_code_buffer_hours` (`migrations_pg/00025_apartment_door_code_buffer_hours.sql`) is a single column constrained to `IN (0, 1)`. TTLock's API accepts arbitrary millisecond timestamps, and `go/internal/doorcodes/lifecycle_cancel.go` (`handleMoves`) already replaces upcoming issued codes whenever `ttlock.StayWindow` changes. Owner approved a 0–6 h cap for each side (2026-12-12). Keep the migration strictly additive for blue/green zero-downtime deploys (`door_code_buffer_hours` remains in place, backfilled into the two new columns).

## 3. Files
- `migrations_pg/00044_apartment_door_code_early_late_hours.sql` (new)
- `go/internal/schema/expected_schema.json`
- `go/internal/schema/testdata/goose_statements_golden.json`
- `go/internal/ttlock/api.go`
- `go/internal/ttlock/client.go`
- `go/internal/doorcodes/helpers.go`
- `go/internal/doorcodes/view.go`
- `go/internal/doorcodes/issue.go`
- `go/internal/doorcodes/reconcile.go`
- `go/internal/doorcodes/lifecycle_cancel.go`
- `go/internal/doorcodes/buffer_choice_test.go`
- `go/internal/web/properties/apartment_detail_data.go`
- `go/internal/web/properties/apartment_detail.go`
- `go/internal/web/properties/apartment_update.go`
- `go/internal/web/properties/apartmentdetail/apartment_detail.tmpl`
- `go/internal/web/properties/apartmentdetail/i18n.json`
- `go/internal/web/properties/door_code_buffer_test.go`
- `static/host.js`
- `go/internal/web/ai/havel_copilot_tools.go`
- `go/internal/web/ai/havel_copilot_exec.go`
- `go/internal/web/ai/havel_copilot_exec_test.go`

## 4. Steps
1. **Additive Postgres migration (`migrations_pg/00044_apartment_door_code_early_late_hours.sql`):**
   - Add two nullable `BIGINT` columns on `apartment`:
     - `door_code_early_hours BIGINT DEFAULT 1 CHECK (door_code_early_hours IS NULL OR (door_code_early_hours >= 0 AND door_code_early_hours <= 6))`
     - `door_code_late_hours BIGINT DEFAULT 1 CHECK (door_code_late_hours IS NULL OR (door_code_late_hours >= 0 AND door_code_late_hours <= 6))`
   - Backfill existing rows from `door_code_buffer_hours`:
     `UPDATE apartment SET door_code_early_hours = COALESCE(door_code_buffer_hours, 1), door_code_late_hours = COALESCE(door_code_buffer_hours, 1) WHERE door_code_early_hours IS NULL OR door_code_late_hours IS NULL;` (or set directly after `ADD COLUMN`).
   - Include `-- +goose Down` dropping both columns.
   - Do NOT drop `door_code_buffer_hours` in this migration (blue/green safety).
   - Update `go/internal/schema/expected_schema.json` and `go/internal/schema/testdata/goose_statements_golden.json` so `go test ./internal/schema/...` and `python3 scripts/migration_guard.py origin/main` pass.
2. **Asymmetric `StayWindow` (`go/internal/ttlock/api.go`, `client.go`):**
   - Add `StayWindowAsymmetric(dateFrom, dateTo string, checkinHour, checkoutHour, earlyHours, lateHours int) (int64, int64, error)` (or update `StayWindow` and all callers) rejecting `earlyHours < 0 || lateHours < 0` with `ErrBufferHours`.
   - Resolve nominal `Europe/Prague` check-in/check-out first, then subtract `time.Duration(earlyHours) * time.Hour` from start and add `time.Duration(lateHours) * time.Hour` to end (preserving exact elapsed hours across DST).
   - Keep `StayWindow(..., bufferHours)` delegating to `StayWindowAsymmetric(..., bufferHours, bufferHours)` if any tests call it, or update all callers cleanly.
3. **Door-code lifecycle (`go/internal/doorcodes/`):**
   - In `helpers.go`, replace/generalize `bufferHoursOf` with `accessHoursOf(h *int64, fallback int) int` accepting `0..6` (else returning `fallback`).
   - In `view.go`, `issue.go`, `reconcile.go`, and `lifecycle_cancel.go`, select `COALESCE(a.door_code_early_hours, a.door_code_buffer_hours)` and `COALESCE(a.door_code_late_hours, a.door_code_buffer_hours)` into `DoorCodeEarlyHours` and `DoorCodeLateHours`, and pass both to `ttlock.StayWindowAsymmetric`.
   - Extend `go/internal/doorcodes/buffer_choice_test.go` to cover:
     - Issuing with asymmetric hours (e.g., `early=3, late=0`).
     - `handleMoves` replacing an upcoming issued code when `door_code_early_hours` or `door_code_late_hours` changes.
     - Revive respecting `late=0` even when `early=3`.
4. **Property settings data, overlap check & save (`go/internal/web/properties/`):**
   - In `apartment_detail_data.go`:
     - Add `DoorCodeEarlyHours int64` and `DoorCodeLateHours int64` to `detailApt`, reading `COALESCE(door_code_early_hours, door_code_buffer_hours, 1)` and `COALESCE(door_code_late_hours, door_code_buffer_hours, 1)`.
     - Update `detailDoor` to carry `EarlyHours int` and `LateHours int` (clamped `0..6`, default `1`).
     - Update `detailHoursOverlap(in, out *int64, early, late int) bool`: `needed := int64(early + late)` instead of `2 * buffer`.
   - In `apartment_detail.go`:
     - Update `detailWindow` and `(*detailView).Window()` to compute `start = int(*in) - w.EarlyHours` and `end = int(*out) + w.LateHours` (handling `StartPrevious` when `start < 0` and `EndNext` when `end >= 24`), and expose `BufferHourOptions` (`[]int{0, 1, 2, 3, 4, 5, 6}`).
   - In `apartment_update.go`:
     - Parse `door_code_early_hours` and `door_code_late_hours` as integers in `0..6` (reject/ignore out-of-range values, same pattern as current `door_code_buffer_hours` handling; also preserve posted valid values on refused save in `draft`).
     - Persist both `door_code_early_hours` and `door_code_late_hours` (and if both are equal and in `0..1`, optionally keep `door_code_buffer_hours` in sync, or leave legacy column untouched).
5. **Property settings UI, live preview & i18n (`apartment_detail.tmpl`, `i18n.json`, `static/host.js`):**
   - In `apartmentdetail/apartment_detail.tmpl`:
     - Replace the `#door_code_buffer_hours` radio group with a 2-column `.grid.two` containing two `<select form="property-settings-form">` fields:
       - `id="door_code_early_hours" name="door_code_early_hours"` (options `0`–`6`)
       - `id="door_code_late_hours" name="door_code_late_hours"` (options `0`–`6`)
     - Update `apartmentdetail.doorwindow` `data-*` attributes to `data-early="{{.EarlyHours}}"` and `data-late="{{.LateHours}}"` and render the dynamic margin sentence accurately for `(0, 0)`, symmetric, and asymmetric combinations.
   - In `static/host.js` (`updateDoorCodeWindows`):
     - Read `select[name="door_code_early_hours"]` and `select[name="door_code_late_hours"]` (falling back to `preview.dataset.early` / `preview.dataset.late`, with backward-compatible fallback to `preview.dataset.buffer` for the onboarding wizard).
     - Compute `start = Number(from) - early` and `end = Number(until) + late`, updating `[data-window-start]`, `[data-window-end]`, and `[data-window-margin]`.
     - Listen for `change` events on `select[name="door_code_early_hours"], select[name="door_code_late_hours"]`.
   - In `go/internal/web/properties/apartmentdetail/i18n.json` (`cs`, `en`, `vi`):
     - Add labels and option text for `0`–`6` hours (exact Czech grammar: `0 hodin`, `1 hodina`, `2–4 hodiny`, `5–6 hodin`; concise copy per Hard Rule 9 — no redundant prose).
   - Update `go/internal/web/properties/door_code_buffer_test.go` to test rendering, saving asymmetric `0..6` values, rejecting out-of-range (`-1`, `7`), and overlap warning calculation.
6. **Havel Copilot (`go/internal/web/ai/`):**
   - In `havel_copilot_tools.go` and `havel_copilot_exec.go`:
     - Add `door_code_early_hours` (integer 0..6) and `door_code_late_hours` (integer 0..6) to `update_property_notes` tool description, JSON schema, `parsePropertyNotes`, `summariseChangedFields`, and SQL `UPDATE`.
     - Keep `door_code_buffer_hours` (0..1) as a backward-compatible alias that sets both `door_code_early_hours` and `door_code_late_hours` when explicit early/late keys are not provided.
   - Update `go/internal/web/ai/havel_copilot_exec_test.go` with tests for asymmetric `0..6` updates and out-of-range rejection (`7`).
7. **UX gate:**
   - Run `test_go_pages_layout_lint_browser.py` with `UBYHOST_REQUIRE_BROWSER=1` (0 skipped).
   - Capture and inspect 390 px, 768 px, and 1280 px screenshots of the property settings `#sec-lock` section, and record per-viewport observations and design-system checklist in the PR and report.

## 5. Do not touch
- `go/internal/web/onboarding/` (wizard keeps showing the default 1 h / 1 h preview on new properties; `host.js` retains fallback to `data-buffer`).
- `door_code_buffer_hours` column removal (leave for a later cleanup migration).
- Per-stay door-code overrides (out of scope).

## 6. Commands
- Migration & schema:
  `cd go && go test ./internal/schema/... -count=1 2>&1 | tail -30`
  `python3 scripts/migration_guard.py origin/main 2>&1 | tail -30`
- Go tests & vet:
  `cd go && gofmt -l . && go vet ./... && go test ./internal/ttlock/... ./internal/doorcodes/... ./internal/web/properties/... ./internal/web/ai/... -count=1 2>&1 | tail -30`
- Browser layout lint (UX gate, 0 skipped):
  `PYTHONPATH=. UBYHOST_REQUIRE_BROWSER=1 python -m pytest tests/test_go_pages_layout_lint_browser.py -q -rs 2>&1 | tail -30`

## 7. Acceptance
- `00044_apartment_door_code_early_late_hours.sql` applies cleanly, backfills existing properties without behavior change, and passes `schema` tests + `migration_guard.py`.
- Property settings `#sec-lock` renders two `0`–`6` hour selects (default `1` and `1`), updates the "Code works from / until" preview live (including midnight wrap), saves asymmetric values, rejects out-of-range values, and triggers the overlap warning when `gap < early + late`.
- TTLock `StayWindowAsymmetric` and door-code issue / move / revive jobs use `door_code_early_hours` and `door_code_late_hours` and pass all unit + DB tests.
- Havel `update_property_notes` supports `door_code_early_hours` and `door_code_late_hours` (0–6).
- `test_go_pages_layout_lint_browser.py` passes with 0 skipped; 390/768/1280 screenshots inspected and documented in the PR.

## 8. Stop and ask
Stop if `migration_guard.py` flags an unexpected schema drift, if any existing `properties` or `doorcodes` test outside this scope fails, or if the layout lint reports a failure on an untouched section.

## 9. Report
`docs/tasks/2163-report.md`.
