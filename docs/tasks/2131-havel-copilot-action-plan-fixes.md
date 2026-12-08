# 2131: Havel Copilot Action Plan schema, validation, and execution fixes

Status: done

## 1. Objective
Fix `propose_action_plan` parameter schemas, defensive normalization, date validation, override clearing, and real execution for `sync_calendars`, `update_property_notes`, `update_stay`, door codes, and `prepare_stay_fee_draft`.

## 2. Context
Hosts hit repeated `propose_action_plan` date-validation failures because `steps[].params` was a bare `{"type":"object"}` with no documented properties. A sweep also uncovered no-op `sync_calendars`, broken `update_property_notes` (`entry_code_guide_url` non-existent column, dropped hours/buffer), unvalidated `update_stay` dates, override clearing bugs, and missing door-code ownership checks.

## 3. Files
- `go/internal/web/ai/havel_copilot_tools.go`
- `go/internal/web/ai/havel_copilot_exec.go`
- `go/internal/web/ai/havel_copilot_prompt.txt`
- `go/internal/web/ai/havel_copilot_exec_test.go`

## 4. Steps
1. Document exact `params` keys for all 14 step types in `HavelCopilotTools()` (`propose_action_plan` description + typed `params.properties`) and `havel_copilot_prompt.txt`.
2. Add `normalizeStepParams` in `havel_copilot_exec.go` (aliases `check_in`/`check_out`, `guest_name`, `apartment_id`, `stay_id`, ISO timestamp trimming) and actionable date errors.
3. Add editable `summary` field on `create_stay` plan cards.
4. Validate `update_stay` dates against existing reservation dates, support `summary`, and pre-fill editable fields safely.
5. Allow `mergeStepOverrides` to clear pre-filled optional fields without inventing empty keys for untouched blank inputs; clear `guest_email` to `NULL` when blanked.
6. Wire `sync_calendars` to `ical.SyncApartment` / `ical.SyncOwner`.
7. Wire `update_property_notes` to `guide_external_url`, `checkin_hour` (0..23), `checkout_hour` (0..23), and `door_code_buffer_hours` (0 or 1), parsing integers including `0`.
8. Check stay ownership in `prepareProposalStep` for `queue_door_code` and `revoke_door_code`.
9. Pass `?month=YYYY-MM` in `prepare_stay_fee_draft` when `period` matches `YYYY-MM`.
10. Add DB-backed and unit tests in `go/internal/web/ai/havel_copilot_exec_test.go`.

## 5. Do not touch
Migrations, `aigateway/` production code, non-Havel packages.

## 6. Commands
From `go/`:
`go test ./internal/web/ai/... ./internal/aigateway/... -count=1 2>&1 | tail -30`

## 7. Acceptance
- All `internal/web/ai` and `internal/aigateway` tests pass with 0 skipped DB tests.
- `gofmt` and `go vet` clean.

## 8. Stop and ask
Schema mismatch or failing tests outside `internal/web/ai`.

## 9. Report
`docs/tasks/2131-report.md`.
