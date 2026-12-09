# 2147: Recoverable Havel execution and shared action path

Status: review

> Numbering note: Originally planned as `2145`, renumbered to `2147` because PR #1456 (`94399025b`) merged calendar sync briefs `2145`–`2146` onto `main` after Brief `2144` (`1fbddcd4b`). Next free goose migration is `00039`.

## 1. Objective
Make Havel Action Plan execution durable and crash-recoverable across interruptions, eliminate the load–execute–save race and ignored save errors in `actions.RunIdempotent`, and route Copilot `create_stay` through the shared `actions.CreateStay` path with explicit overlap policy, preserved guest claim-link behavior, and durable, visible PMS availability outbox propagation.

## 2. Context & verified baseline
- Verified commit on GitHub `main`: `94399025b5f24b447b7d6845d4d29e98ab5c53b3` (includes Brief `2144` / PR #1455 at `1fbddcd4b6d417e4266fccb1022a1e8b3c3afe84` and PR #1456).
- Exact file and line anchors inspected on `origin/main`:
  - `migrations_pg/00030_havel_copilot.sql:L38-L54` (`havel_action_proposal` CHECK constraint allows only `('pending', 'confirmed', 'cancelled', 'expired', 'failed')`; no `'executing'` state and no per-step outcome table).
  - `migrations_pg/00031_agentic_spine.sql:L39-L52` (`action_key` has PK `(owner_user_id, action_name, idempotency_key)` with `result_json` only; no in-progress state or lease column).
  - `go/internal/web/ai/havel_copilot_threads.go:L80-L99` (`HavelActionProposal` struct and status list).
  - `go/internal/web/ai/havel_copilot_threads.go:L358-L405` (`ClaimApprovedProposal` immediately sets `status = 'confirmed'` before any step executes).
  - `go/internal/web/ai/havel_copilot_threads.go:L431-L441` (`FinishProposal` returns `nil` when `!s.Available(ctx)`, ignores `json.Marshal` error, and updates without checking `status = 'executing'`).
  - `go/internal/web/ai/havel_copilot_handlers.go:L397-L481` (`confirmActionHandler` rejects any `status != "pending"` with `409` at `L436`, cannot recover an interrupted `executing` or already-completed proposal on retry, and discards `FinishProposal` error at `L472` via `_ = store.FinishProposal(...)`).
  - `go/internal/web/ai/havel_copilot_exec.go:L430-L496` (`ExecuteActionProposal` / `ExecuteActionProposalWithConfirm` runs steps with no durable per-step outcome persistence or deterministic operation key; cross-step `from_step_N` chaining lives only in memory).
  - `go/internal/web/ai/havel_copilot_exec.go:L509-L548` (`executeOneStep` `case "create_stay"` bypasses `actions.CreateStay`, inserts directly with random `uid := "havel-" + randomProposalID()`, performs no overlap check, calls `maybeStartClaimAfterCreateStay` at `L541`, and discards `_ = pms.SyncApartmentAvailability(...)` at `L542`).
  - `go/internal/web/ai/havel_copilot_claim.go:L18-L35` (`maybeStartClaimAfterCreateStay` hook invoked after Copilot `create_stay`).
  - `go/internal/actions/actions.go:L138-L176` (`sqlStayOverlapCheck`, `sqlStayIdempotencyLookup`, `sqlInsertManualStay`), `L311-L381` (`ValidateCreateStayInput`), and `L740-L890` (`CreateStay`: checks `overlap` at `L768-L772` without enforcing an overlap policy, checks `sqlStayIdempotencyLookup` outside `tx` at `L780-L806`, and discards `_ = pms.SyncApartmentAvailability(...)` after commit at `L859`).
  - `go/internal/actions/types.go:L171-L196` (`CreateStayInput`, `CreateStayData`).
  - `go/internal/actions/idempotency.go:L19-L157` (`IdempotencyStore`, `PGIdempotencyStore`, `MemoryIdempotencyStore`, `RunIdempotent`: load–execute–save race at `L142-L155`, ignored `store.Save` error at `L153`, and `string(rune(ownerID))` key bug in `MemoryIdempotencyStore.mapKey` at `L94`).
  - `go/internal/web/ai/havel_actions.go:L446-L539` (`HavelConfirmActionHandler` invokes `actions.CreateStay` at `L497`).
  - `go/internal/pms/inventory.go:L17-L155` (`LockApartmentInventoryTx`, `EnqueueEffectiveAvailabilityTx`, `SyncApartmentAvailability`).
- Existing callers of `actions.RunIdempotent`: `go/internal/intake/handler.go:L153` and `go/internal/actions/agentic_spine_test.go:L31-L55`.

## 3. Files (permitted edit scope)
- `migrations_pg/00039_havel_recoverable_execution.sql` (new)
- `go/internal/schema/testdata/goose_statements_golden.json` (regenerated via `go test ./internal/schema -update-golden`)
- `go/internal/actions/idempotency.go`
- `go/internal/actions/types.go`
- `go/internal/actions/actions.go`
- `go/internal/actions/agentic_spine_test.go`
- `go/internal/actions/actions_test.go` (or new `go/internal/actions/create_stay_recovery_test.go`)
- `go/internal/web/ai/havel_copilot_threads.go`
- `go/internal/web/ai/havel_copilot_exec.go`
- `go/internal/web/ai/havel_copilot_handlers.go`
- `go/internal/web/ai/havel_actions.go`
- `go/internal/web/ai/havel_copilot_exec_test.go`
- `go/internal/web/ai/havel_copilot_approval_test.go`
- `go/internal/web/ai/havel_copilot_recovery_test.go` (new)
- `go/internal/web/stays/havel_create_claim_test.go` (only if signature/fixture adjustment is required)

## 4. Steps
1. **Schema migration (`migrations_pg/00039_havel_recoverable_execution.sql`) + schema golden**
   - Add Postgres-portable goose Up/Down migration:
     - Alter `public.havel_action_proposal`:
       - Replace `havel_action_proposal_status_check` to allow `'pending'`, `'executing'`, `'confirmed'`, `'cancelled'`, `'expired'`, `'failed'`.
       - Add `execution_lease_until text COLLATE pg_catalog."C"`.
     - Create `public.havel_proposal_step_outcome`:
       - `proposal_id text NOT NULL REFERENCES public.havel_action_proposal(id) ON DELETE CASCADE`
       - `revision bigint NOT NULL`
       - `step_index integer NOT NULL`
       - `operation_key text NOT NULL COLLATE pg_catalog."C"`
       - `step_type text NOT NULL COLLATE pg_catalog."C"`
       - `status text NOT NULL COLLATE pg_catalog."C"` (`CHECK (status IN ('executing', 'succeeded', 'failed'))`)
       - `result_json text NOT NULL DEFAULT '{}' COLLATE pg_catalog."C"`
       - `error_text text NOT NULL DEFAULT '' COLLATE pg_catalog."C"`
       - `started_at text NOT NULL COLLATE pg_catalog."C"`
       - `finished_at text COLLATE pg_catalog."C"`
       - `PRIMARY KEY (proposal_id, revision, step_index)` and `UNIQUE (operation_key)`.
     - Alter `public.action_key`:
       - Add `state text NOT NULL DEFAULT 'completed' COLLATE pg_catalog."C"` with `CHECK (state IN ('in_progress', 'completed'))`.
       - Add `lease_until text COLLATE pg_catalog."C"`.
   - Regenerate `go/internal/schema/testdata/goose_statements_golden.json` with `cd go && go test ./internal/schema -update-golden`.

2. **Eliminate load–execute–save race and silent save errors in `actions.RunIdempotent` (`go/internal/actions/idempotency.go`)**
   - Define `ErrIdempotencyInProgress = errors.New("idempotency_in_progress")` and a default execution lease duration (e.g. `DefaultIdempotencyLease = 60 * time.Second`).
   - Upgrade `IdempotencyStore` (and both `PGIdempotencyStore` and `MemoryIdempotencyStore`) to atomic claim/complete/release semantics:
     - `Acquire(ctx, actor, actionName, key, now, leaseUntil, expiresAt)` atomically:
       - Returns `(cachedPayload, hit=true, nil)` if a non-expired `state = 'completed'` row exists.
       - Inserts `state = 'in_progress'` (or reclaims an expired / stale-lease row where `expires_at < now` or `(state = 'in_progress' AND COALESCE(lease_until, '') < now)`) and returns `(nil, false, nil)`.
       - Returns `(nil, false, ErrIdempotencyInProgress)` when another caller holds a live `'in_progress'` lease.
     - `Complete(ctx, ownerID, actionName, key, payload, expiresAt)` transitions `'in_progress'` -> `'completed'` with `result_json = payload` and returns any error.
     - `Release(ctx, ownerID, actionName, key)` deletes an `'in_progress'` reservation when `fn(ctx)` returns an error so retries can re-attempt.
   - In `RunIdempotent`:
     - Propagate `Acquire` and `Complete` errors (never `_ = store.Save(...)`).
     - If `fn(ctx)` fails, call `Release` before returning the error.
     - Fix `MemoryIdempotencyStore.mapKey` (`L94`) to use `strconv.FormatInt(ownerID, 10)` instead of `string(rune(ownerID))`.
   - Verify `go/internal/intake/handler.go` compiles and its tests remain green without behavioral regression.

3. **Durable `executing` claim, per-step outcomes, and recovery (`havel_copilot_threads.go`, `havel_copilot_exec.go`, `havel_copilot_handlers.go`)**
   - Add `HavelExecutionLeaseTTL = 60 * time.Second` and deterministic `ProposalStepOperationKey(proposalID string, revision int64, stepIndex int) string` returning `fmt.Sprintf("havel:%s:r%d:s%d", proposalID, revision, stepIndex)`.
   - Update `ClaimApprovedProposal` (`havel_copilot_threads.go:L358-L405`) to transition `status = 'executing'` (NOT `'confirmed'`) and set `execution_lease_until = copilotTS(now.Add(HavelExecutionLeaseTTL))`.
   - Add `CopilotStore` helpers:
     - `ReclaimStaleExecution(ctx, ownerID, proposalID string, expectedRevision int64, approvalDigest string, now time.Time) (*HavelActionProposal, error)`: atomically renews `execution_lease_until` when `status = 'executing' AND execution_lease_until < $now` for the same `owner_user_id`, `revision`, and `approval_digest`.
     - `LoadStepOutcomes(ctx, proposalID string, revision int64) (map[int]HavelStepOutcome, error)`
     - `BeginStepOutcome(ctx, proposalID string, revision int64, stepIndex int, opKey, stepType string, now time.Time) error`
     - `FinishStepOutcome(ctx, proposalID string, revision int64, stepIndex int, status string, res HavelStepResult, errText string, now time.Time) error`
   - Harden `FinishProposal` (`havel_copilot_threads.go:L431-L441`):
     - Return an error when `!s.Available(ctx)`, when `json.Marshal` fails, or when `Exec` fails or affects 0 rows (`WHERE id = $1 AND owner_user_id = $2 AND status = 'executing'`).
   - Update `ExecuteActionProposalWithConfirm` (`havel_copilot_exec.go:L436-L496`):
     - Load existing step outcomes for `(p.ID, p.Revision)` before entering the step loop.
     - For each step `i`:
       - If an outcome exists with `status == "succeeded"`, replay its persisted `HavelStepResult` (restoring `stepResIDs[i+1]` for `from_step_N` chaining and `navigateTo`) without re-executing the step.
       - If an outcome exists with `status == "failed"`, replay the failure and stop.
       - Otherwise record `BeginStepOutcome` with `opKey := ProposalStepOperationKey(p.ID, p.Revision, i)`, pass `opKey` into `executeOneStep`, and immediately persist `FinishStepOutcome` (`succeeded` or `failed`) before moving to the next step.
   - Update `confirmActionHandler` (`havel_copilot_handlers.go:L397-L481`):
     - When `proposal.Status == "pending"`: validate overrides/revision/digest as today, claim into `'executing'`, execute, and call `FinishProposal`.
     - When `proposal.Status == "confirmed"` or `"failed"`: if the caller's revision/merged-steps digest matches `proposal.ApprovalDigest`, return `200` with the recorded `results`/`navigate_to`/`status` and `"recovered": true` without re-executing; if digest or revision differs, return `409`.
     - When `proposal.Status == "executing"`:
       - Verify caller's revision and approval digest match `proposal.ApprovalDigest` (else `409`).
       - If `execution_lease_until >= now`, return `409` (`proposal_in_progress`).
       - If `execution_lease_until < now`, atomically reclaim via `ReclaimStaleExecution` (if nil, another worker reclaimed it -> `409`), resume `ExecuteActionProposal` (which replays completed steps and runs only remaining steps), and call `FinishProposal`.
     - Propagate `FinishProposal` errors instead of discarding them: log/return `500` (`finish_failed`) so an interrupted finalization is never reported as silent success and can be cleanly recovered on retry.

4. **Route Copilot `create_stay` through `actions.CreateStay`, explicit overlap policy, claim-link preservation, and durable PMS availability outbox (`actions.go`, `types.go`, `havel_copilot_exec.go`, `havel_actions.go`)**
   - Extend `CreateStayInput` (`go/internal/actions/types.go:L171-L180`) with:
     - `Summary string` (optional; persisted to `reservation.summary` when set)
     - `OverlapPolicy string` (`""` / `"warn"` = allow with `Overlap: true` warning; `"reject"` = return `&ActionError{Code: ErrConflict, Field: "date_from", ...}` when active non-demo overlap exists).
   - Extend `CreateStayData` (`go/internal/actions/types.go:L183-L195`) with:
     - `AvailabilitySyncStatus string` (`"enqueued"` | `"unmapped"` | `"failed"`)
     - `AvailabilitySyncError string` (non-empty when outbox enqueue fails).
   - Update `actions.CreateStay` (`go/internal/actions/actions.go:L740-L890`):
     - Acquire `pms.LockApartmentInventoryTx(ctx, tx, aptID)` inside the stay creation transaction so overlap checks, idempotency lookup, stay insert, and PMS availability outbox enqueue are serialized per apartment.
     - Perform `sqlStayIdempotencyLookup` **inside `tx`** after acquiring the apartment lock so concurrent calls with the same `IdempotencyKey` cannot both insert a reservation; return `IdempotentHit: true` on hit.
     - Enforce `OverlapPolicy`: check `sqlStayOverlapCheck` inside `tx`; when `overlap && clean.OverlapPolicy == OverlapReject`, roll back and return `*ActionError{Code: ErrConflict, Field: "date_from"}`.
     - Persist `summary` and `declared_guests` / `expected_guests_override` consistently with `sqlInsertManualStay`.
     - Inside the same `tx`, when `public.pms_property_map` exists, call `pms.EnqueueEffectiveAvailabilityTx(ctx, tx, actor.OwnerUserID, aptID, "channex", daySet, now)` instead of calling `_ = pms.SyncApartmentAvailability(...)` after commit:
       - If the apartment is mapped and enqueue succeeds, set `AvailabilitySyncStatus = "enqueued"`.
       - If the apartment is unmapped (or `pms_property_map` table is absent), set `AvailabilitySyncStatus = "unmapped"`.
       - If enqueue fails, do **not** discard the error: record a durable failure or surface `AvailabilitySyncStatus = "failed"` and `AvailabilitySyncError` (or return error if the outbox write itself failed inside `tx`, with a clean injectable hook/fault point so tests can verify propagation failure surfacing).
   - Update `executeOneStep` `case "create_stay"` (`go/internal/web/ai/havel_copilot_exec.go:L513-L548`):
     - Route directly through `actions.CreateStay(ctx, pool, actions.Actor{Type: actions.ActorHavel, OwnerUserID: ownerID}, in, false)` with `IdempotencyKey: opKey`.
     - Define overlap policy explicitly for Copilot: default `OverlapPolicy = actions.OverlapReject` unless `params["allow_overlap"] == true` (when the step proposal already flagged `Overlap: true` and the host explicitly approved it).
     - Preserve `maybeStartClaimAfterCreateStay(...)` (`havel_copilot_claim.go:L18-L35`) when `!res.Data.IdempotentHit` so guest claim mail still fires on fresh stay creation and is **never** duplicated on retry/recovery.
     - Surface `res.Data.AvailabilitySyncStatus` and `res.Data.AvailabilitySyncError` on `HavelStepResult.Data` / `Detail` so any PMS propagation failure is visible to the host and audit trail.
   - Verify `HavelConfirmActionHandler` (`go/internal/web/ai/havel_actions.go:L446-L539`) continues to work cleanly with `actions.CreateStay` (including `ErrConflict` -> `409` and surfacing `availability_sync_status` in JSON response).

5. **Tests**
   - Add `go/internal/web/ai/havel_copilot_recovery_test.go` covering every interruption and recovery case in Section 7.
   - Update/add tests in `go/internal/actions/agentic_spine_test.go` and `go/internal/actions/actions_test.go` (or `create_stay_recovery_test.go`) for `RunIdempotent` concurrency/save-error propagation, `CreateStay` overlap policy, concurrent idempotency, and PMS availability outbox enqueue/failure surfacing.
   - Run schema golden check (`./internal/schema`) and intake check (`./internal/intake/...`) in addition to `./internal/actions/...`, `./internal/web/ai/...`, and `./internal/web/stays/...`.

## 5. Do not touch
- `go/internal/web/inbox/*` (deferred to Brief `2148`)
- `go/internal/web/ai/leon_*` (deferred to Brief `2148`)
- `go/internal/mcp/*` (hardening deferred to Brief `2149`)
- `go/internal/aigateway/*` (deferred to Brief `2149`)
- Feature flags, env files, deploy scripts, or `main`.

## 6. Commands
From `go/`:
```bash
go test ./internal/schema -update-golden 2>&1 | tail -30
go test ./internal/schema/... ./internal/actions/... ./internal/intake/... ./internal/web/ai/... ./internal/web/stays/... -count=1 2>&1 | tail -30
go vet ./internal/schema/... ./internal/actions/... ./internal/intake/... ./internal/web/ai/... ./internal/web/stays/... 2>&1 | tail -30
```
From repo root:
```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance
All tests in `./internal/schema/...`, `./internal/actions/...`, `./internal/intake/...`, `./internal/web/ai/...`, and `./internal/web/stays/...` pass with **0 DB-gated test skips**, explicitly covering:
1. **Interruption after claim**: Proposal claimed into `executing` with expired lease; retry reclaims and executes all steps once, reaching `confirmed` with recorded `havel_proposal_step_outcome` rows.
2. **Interruption between steps**: Multi-step proposal (e.g., `create_stay` + `prepare_invoice_draft` with `from_step_1`) where step 1 succeeded and was persisted, then execution stopped before step 2; retry after lease expiry replays step 1 from `havel_proposal_step_outcome` without creating a second stay or resending claim mail, resolves `from_step_1`, executes step 2, and finalizes as `confirmed`.
3. **Interruption after DB write before HTTP response / `FinishProposal` failure**:
   - Step writes succeed and `FinishProposal` fails (or returns error): `confirmActionHandler` propagates the error (never silent `200` on failed finalization), and a subsequent retry recovers the completed step outcomes without repeating side effects and finalizes cleanly.
   - Retry after `FinishProposal` already succeeded (`status = 'confirmed'`) with matching digest returns the original recorded result (`200`, `recovered: true`) without repeating side effects; retry with mismatched digest/revision returns `409`.
4. **Concurrent execution guard**: Two concurrent `POST /havel/actions/{id}/confirm` calls while live lease is held result in one execution and one `409` (`proposal_in_progress` / `proposal_expired_or_used`).
5. **`RunIdempotent` race & error propagation**:
   - Concurrent callers with the same `(owner, action, key)` execute `fn` at most once (second receives `ErrIdempotencyInProgress` or replays completed result).
   - A `Complete` / storage error is returned to the caller instead of silently discarded.
   - Failed `fn` releases the in-progress lock so a subsequent retry executes `fn`.
   - `MemoryIdempotencyStore` isolates distinct multi-digit owner IDs (no `string(rune(ownerID))` bug).
6. **Shared `actions.CreateStay` path**:
   - Copilot `create_stay` goes through `actions.CreateStay` with deterministic `IdempotencyKey` (`havel:<proposal_id>:r<rev>:s<idx>`).
   - Overlap policy is explicit and tested: `OverlapReject` returns `ErrConflict` when an active non-demo stay overlaps; explicit `OverlapWarn` / `allow_overlap` succeeds with `Overlap: true`.
   - Guest claim-link behavior (`maybeStartClaimAfterCreateStay`) still fires on fresh Copilot `create_stay` and does NOT fire twice on idempotent replay/recovery.
   - PMS availability propagation writes a durable `pms_ari_outbox` row atomically inside the stay transaction for mapped apartments, and outbox enqueue failure is surfaced explicitly (never swallowed with `_ = ...`).
7. `gofmt`, `go vet`, `TestGooseFilesMatchPython` (via `./internal/schema`), and `python3 scripts/context_lint.py` clean.

### Rollout gate
- Keep `UBYHOST_MCP_ENABLED` mutations disabled and `UBYHOST_HAVEL_ACTIONS` under owner control.
- Keep Leon Inbox auto-send disabled.
- Keep PR as a draft until all CI checks (including `TestGooseFilesMatchPython` and Postgres DB tests) are green and reviewed.

### Recovery behavior
- Every claimed proposal moves to `executing` with a bounded `execution_lease_until`.
- Each step records its outcome in `havel_proposal_step_outcome` keyed by `(proposal_id, revision, step_index)` and deterministic `operation_key`.
- Any crash after claim, between steps, or after DB write before HTTP response leaves durable state that a retry can resume or return idempotently without duplicating completed stays, invoices, cleanings, or guest claim emails.
- `FinishProposal` errors are propagated; no partial execution is silently marked `confirmed`.

### Verification scope
- **Inspected on `origin/main` (`94399025b5f24b447b7d6845d4d29e98ab5c53b3`)**: `migrations_pg/00030_havel_copilot.sql`, `migrations_pg/00031_agentic_spine.sql`, `migrations_pg/00038_havel_action_approval.sql`, `go/internal/web/ai/havel_copilot_threads.go`, `go/internal/web/ai/havel_copilot_exec.go`, `go/internal/web/ai/havel_copilot_handlers.go`, `go/internal/web/ai/havel_copilot_claim.go`, `go/internal/web/ai/havel_actions.go`, `go/internal/actions/actions.go`, `go/internal/actions/types.go`, `go/internal/actions/idempotency.go`, `go/internal/pms/inventory.go`.
- **Unverified until executor runs**: Live Postgres migration `00039` up/down, schema golden update (`TestGooseFilesMatchPython`), and all Go unit/DB tests under `UBYHOST_TEST_DATABASE_URL`.

## 8. Stop and ask
Stop if:
- Any existing host UI caller or test expects `actions.CreateStay` with empty `OverlapPolicy` to reject overlaps by default instead of returning `Overlap: true` (verify `go/internal/actions/*_test.go` before deciding default when `OverlapPolicy == ""`).
- `sqlInsertManualStay` changing `expected_guests_override` vs `declared_guests` conflicts with existing stays/UbyPort expectations (verify how `reservation.declared_guests` and `expected_guests_override` are read by guest/stays tests).

## 9. Report
`docs/tasks/2147-report.md`.
