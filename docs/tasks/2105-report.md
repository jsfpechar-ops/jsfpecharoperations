# 2105 report

Status: blocked

## Files changed

None. Steps 1 to 3 were not applied. Only this report and the brief Status line changed.

## Anchors (§2)

- `havel_copilot_leon_tools.go`: `func AgenticCopilotTools()` found at line 16.
- `ORDER BY position ASC, id ASC LIMIT 50` found verbatim at line 143 (brief says 130; text matches, line drifted).
- `mcp/server.go`: `case "triage_exceptions":` found at line 340 (brief says 290).
- `mcp/server_test.go`: `"calculate_ubyport_deadline", "check_reporting_duty",` found at line 50 (brief says 46).

## §6 baseline (unchanged base, no edits)

- `gofmt -l` on the four dirs: `internal/trustladder/` does not exist, so gofmt reports stat error.
- `go vet ./...` and `go build ./...`: no output (clean).
- `go test` on agentruntime, web/ai, mcp, cmd/ubyhost-web: ok. Trustladder pattern fails with setup failed because the package is missing.
- `App` pytest `test_go_compose_env_parity.py`: 3 passed.
- `context_lint.py`: OK (warnings only).

## §7 acceptance

None ticked. The new packages and wiring do not exist.

## Deviations

- Done: none. Left: steps 1, 2, 3.
- Step 1 gives a spec, not code. It needs `guide_item` column defaults and an `audit` insert shape. Neither is in the brief or in a file the brief names.
- Step 2 needs the fields of `telemetry.ZeroTouchSummary`, which is in `go/internal/telemetry/telemetry.go`. That file is not named in §3, so I did not open it.
- Brief Status was set to `blocked`, not `review`, because no code exists to review.

## Questions

1. Confirm the exact `guide_item` insert shape and the `audit` table columns for step 1.
2. Confirm `telemetry.ZeroTouchSummary` field names, or name `go/internal/telemetry/telemetry.go` in §3.
3. Confirm the `BuildGuideCardDraft` topic keywords and placeholder text, or provide the code.

## Owner steps left

- Answer the questions above, or give the brief exact code for steps 1 to 3.
