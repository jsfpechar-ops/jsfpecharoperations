# 2147 report

Status: review

## Files changed (uncommitted, working tree)

- `migrations_pg/00039_havel_recoverable_execution.sql` (new), `go/internal/schema/testdata/goose_statements_golden.json`: step 1.
- `go/internal/actions/idempotency.go`, `types.go`, `actions.go`, `agentic_spine_test.go`: steps 2 and 4.
- `go/internal/actions/create_stay_recovery_test.go`: `updated_at` added to the outbox-failure `pms_property_map` fixture; new `TestPGIdempotencyStoreConcurrentRunExecutesOnce` and `TestPGIdempotencyStoreErrorsPropagateAndFailureReleases`.
- `go/internal/web/ai/havel_copilot_threads.go`, `havel_copilot_exec.go`, `havel_copilot_handlers.go`, `havel_actions.go`: steps 3 and 4.
- `go/internal/web/ai/havel_copilot_recovery_test.go` (new): `TestHavelConfirmRecoveryHTTP` with 4 subtests (confirmed replay 200, confirmed mismatch 409, executing live lease 409, executing expired lease 200).
- `go/internal/web/ai/havel_copilot_exec_test.go`, `go/internal/web/stays/havel_create_claim_test.go`: fixture fixes (save proposal before execution).

## Commands and results (run from `go/` with `/tmp/ubyhost_test.env` sourced)

- `go test ./internal/schema/... ./internal/actions/... ./internal/intake/... ./internal/web/ai/... ./internal/web/stays/... -count=1`: all five `ok`, no FAIL.
- `go vet` on the same packages: no output (clean).
- `gofmt -l` on the changed packages: no output (clean).
- `python3 scripts/context_lint.py` (repo root): `context lint: OK`, exit 0. The WARN lines are existing brief-name collisions and do not fail the lint.
- Verbose run for counts: PASS=452, FAIL=0, SKIP=3. The 3 skips are `TestClaimOpsSignedOutRedirects`, `TestGuestEditSignedOutRedirects`, `TestGuestLifecycleSignedOutRedirects`: unconditional `t.Skip` in `web/stays`, predating this brief. DB-gated skips: 0.

## Section 7 status

1. Interruption after claim: done. `TestHavelRecoveryReclaimsExpiredLeaseAndRunsOnce` and the HTTP expired-lease subtest (stays=1, outcome=1).
2. Interruption between steps: partial. `TestHavelRecoveryReplaysCompletedStepBetweenSteps` asserts one stay and both steps OK. No test asserts zero extra claim mail.
3. FinishProposal failure and recovery: partial. Store-level `TestHavelRecoveryFinishFailureIsSurfacedAndRetryable`. HTTP `recovered: true` 200 and mismatch 409 are covered by the new subtests. The HTTP `finish_failed` 500 path has no test.
4. Concurrent execution guard: done. `TestHavelConfirmConcurrentRequestsExecuteOnce` (one 200, one 409) and the HTTP live-lease 409 `proposal_in_progress` subtest.
5. `RunIdempotent` race and error propagation: done. `TestPGIdempotencyStoreConcurrentRunExecutesOnce`, `TestPGIdempotencyStoreErrorsPropagateAndFailureReleases`, `TestMemoryIdempotencyIsolatesLargeOwnerIDs`.
6. Shared `actions.CreateStay` path: mostly done. Overlap policy: `TestCreateStayOverlapPolicy`, `TestHavelRecoveryCreateStayOverlapPolicy`. Outbox and failure surfacing: `TestCreateStayEnqueuesPMSAvailability`, `TestCreateStayAvailabilityOutboxFailureIsSurfaced`. Deterministic key: `havel_copilot_exec.go` L502 and L583 (`IdempotencyKey: opKey`). Claim-link: `TestHavelCreateStayStartClaimEnqueuesOutbox` passes; I did not re-read its replay assertion, so "no duplicate on replay" is not confirmed by me.
7. gofmt, vet, schema golden (`./internal/schema` passes), context lint: done.

## Deviations

- Not committed or pushed, per the instruction for this run. No PR opened.
- The brief's `go test ./internal/schema -update-golden` was not rerun. The golden was regenerated in step 1, and the schema package passes.
- `sqlInsertManualStay` and the Copilot `create_stay` path write both `declared_guests` and `expected_guests_override` = `GuestCount` (default 1). This is the orchestrator-confirmed decision.
- Items 2, 3 (HTTP `finish_failed`) and the claim-link replay check above are partial.

## Questions

- Still open from the earlier handover: should `FinishProposal` on a `pending` proposal (interrupted flow) be an error? The current code treats it as an error.

## Owner steps left

- Review the working tree, commit, and open a draft PR. This was not done here, per the instruction for this run.
