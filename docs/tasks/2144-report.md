# 2144 report: MCP approval boundary

Status: review

## Files changed (uncommitted, in working tree)
- `migrations_pg/00038_havel_action_approval.sql` (new, earlier run): goose Up/Down adding approval and revision columns.
- `go/internal/mcp/server.go` (earlier run): `confirm_action_plan` removed from `tools/list`; `callTool` returns `mcp_confirm_disabled` without DB access; `get_action_plan_status` added (owner-scoped `GetProposal`); `cancel_action_plan` strict args; `decodeStrictArgs` helper.
- `go/internal/mcp/server_test.go` (this run): asserts `confirm_action_plan` is absent from `tools/list`.
- `go/internal/mcp/mcp_test.go` (this run): asserts `confirm_action_plan` is absent from `tools/list` in `TestMCPHTTPHandler`; adds `mcpTestPool` (Postgres fixture, same approach as the `ai` package helper) and `TestMCPActionPlanBoundaryDB`.
- `go/internal/web/ai/havel_copilot_threads.go`, `havel_copilot_exec.go`, `havel_copilot_exec_test.go`, `go/internal/web/stays/havel_create_claim_test.go` (earlier run): approval digest, `ClaimApprovedProposal`, override allowlist, approval gate.
- `go/internal/web/ai/havel_copilot_handlers.go` (this run): `confirmActionHandler` now calls `c.on(r.Context())` right after `enter`; returns `500 server_error` on error and `403 havel_disabled` when Havel is off. This runs before any proposal is loaded or claimed.
- `go/internal/web/ai/havel_copilot_approval_test.go` (this run): adds `TestHavelConfirmHavelOffReturnsForbiddenAndKeepsPending`.
- `docs/tasks/2144-report.md`: this file.

## Gaps closed in this run
1. Havel entitlement: `confirmActionHandler` enforces `on`. `TestHavelConfirmHavelOffReturnsForbiddenAndKeepsPending` checks `403` with `havel_disabled` and the proposal still `pending`. Happy-path confirm tests already use `havelNewRig`, which sets `UBYHOST_AI_FEATURES=havel` through `havelTEnv`, so no change was needed there.
2. `confirm_action_plan` absent from `tools/list`: asserted in `server_test.go` and in `mcp_test.go`.
3. MCP DB boundary (`TestMCPActionPlanBoundaryDB`, real Postgres, real `OwnerAllowed` gate with `UBYHOST_BILLING_ENABLED=1` and `billing_account` rows `status=active`, `plan=max` for both owners):
   - Owner A `confirm_action_plan` with `confirm=true`: `IsError: true`, `mcp_confirm_disabled`; proposal `pending`.
   - Owner A `get_action_plan_status`: `IsError: false`, `status=pending`, `revision=1`.
   - Owner B `get_action_plan_status` on A's proposal: `IsError: true`, `proposal not found`.
   - Owner B `cancel_action_plan` on A's proposal: `cancelled: false`; proposal still `pending`.
   - Owner A token revoked with `RevokeTokenWithStore`; `/mcp` returns `401`; proposal still `pending`.

## Checks run (from `go/`, `UBYHOST_TEST_DATABASE_URL` set)
- `gofmt -l ./internal/mcp ./internal/web/ai ./internal/web/stays`: no output.
- `go vet ./internal/mcp/... ./internal/web/ai/... ./internal/web/stays/... 2>&1 | tail -30`: no output, exit 0.
- `go test ./internal/mcp/... ./internal/web/ai/... ./internal/web/stays/... -count=1 2>&1 | tail -30`:
  ```
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mcp	0.364s
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai	45.034s
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays	8.133s
  ```
- Verbose run, same packages: PASS=383, FAIL=0, SKIP=3. The 3 skips are `TestClaimOpsSignedOutRedirects`, `TestGuestEditSignedOutRedirects`, and `TestGuestLifecycleSignedOutRedirects` in `stays`. They call an unconditional `t.Skip` in the source (not gated on `UBYHOST_TEST_DATABASE_URL`) and predate this change. No DB-gated test was skipped.

## Acceptance (brief section 7)
1. MCP `confirm=true` rejected, absent from `tools/list`, proposal stays `pending`: met (DB test plus `tools/list` asserts).
2. Cross-owner (MCP status, MCP cancel, browser confirm): met. Browser confirm returns `404`, MCP returns `proposal not found` and `cancelled: false`, and the proposal stays `pending`.
3. Malformed, oversized, and unknown browser input returns `400`/`413`/`415` and leaves the proposal `pending`: met (earlier run, table test).
4. Target and parameter tampering returns `400` before claim, and post-approval mutation is refused: met (earlier run).
5. Revoked access: unauthenticated and missing-CSRF requests return the app's login redirect (`303`), not `401`/`403`. Havel-off returns `403 havel_disabled`. A revoked MCP token returns `401`. The proposal stays `pending` in every case.
6. Concurrency: two parallel confirms give one `200` and one `409`: met.
7. `gofmt` and `go vet` clean: met.

## Deviations
- The brief says `mcp_test.go` already has a Postgres fixture. It did not. The fixture was added here, using the same migration-applying approach as the `ai` helper.
- Brief section 8 (check the Action Plan Card template for hidden form fields) is not done. The handler rejects any key outside the step allowlist with `400 invalid_override`, so an extra field from the live card would block confirmation. Check the template before deploy.
- Migration 00038 was exercised only through the test harness, which runs every `migrations_pg` Up section. Live goose Up and Down were not run.
- Not committed or pushed. The task's instruction was explicit on this, and it overrides the default commit-and-push flow.
- Tool-call count: this run went past the 25-call checkpoint to finish the MCP fixture and fix one `billing_account` NOT NULL error.

## Questions
- None blocking.

## Owner or orchestrator steps left
- Check the live Action Plan Card template for hidden fields (brief section 8).
- Review, then commit and push the working tree.
