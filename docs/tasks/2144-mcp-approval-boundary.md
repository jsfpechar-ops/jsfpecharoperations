# 2144: MCP approval boundary and strict Havel browser confirmation

Status: done

## 1. Objective
Remove MCP's ability to confirm or execute an Action Plan using a caller-supplied `confirm=true` boolean, harden Havel browser confirmation against malformed/oversized/unknown/tampered inputs, and bind server-recorded human approval to owner, approving user, canonical target and parameters, proposal revision, and expiry.

## 2. Context & verified baseline
- Verified commit on GitHub `main`: `1dbdbb06085e03892eb2b6995a50790a7a78c3bd` (local checkout matches `origin/main`; 0 commits ahead; no findings from `havel-leon-agentic-readiness-review.md` have been fixed yet).
- Static inspection anchors:
  - `go/internal/mcp/server.go:L70` (`initialize` instructions advertise `confirm_action_plan`).
  - `go/internal/mcp/server.go:L99-L132` (`listTools()` exposes `confirm_action_plan` at `L120-L124` and `cancel_action_plan` at `L125-L129`).
  - `go/internal/mcp/server.go:L170-L199` (`callTool` `case "confirm_action_plan"` accepts caller-supplied `confirm=true` and free-form `overrides`, claims the proposal, calls `ai.ExecuteActionProposalWithConfirm(..., args.Confirm)`, and discards `FinishProposal` error).
  - `go/internal/mcp/server.go:L201-L212` (`callTool` `case "cancel_action_plan"` ignores JSON unmarshal errors).
  - `go/internal/web/ai/havel_copilot_handlers.go:L299-L356` (`confirmActionHandler` discards JSON decode error at `L315` and `r.ParseForm()` error at `L320`, lacks body size cap on form posts and unknown-field rejection, and claims/executes before validating input).
  - `go/internal/web/ai/havel_copilot_exec.go:L148-L155,L182-L189,L207-L211,L255-L261` (`step.Editable` definitions for `create_stay`, `update_stay`, `create_cleaning`, `prepare_invoice_draft`).
  - `go/internal/web/ai/havel_copilot_exec.go:L341-L399` (`ExecuteActionProposal` / `ExecuteActionProposalWithConfirm`).
  - `go/internal/web/ai/havel_copilot_exec.go:L737-L770` (`clearableStepParams` and `mergeStepOverrides` accept arbitrary override keys, including target/identity keys such as `property_id` or `reservation_id`).
  - `go/internal/web/ai/havel_copilot_threads.go:L51-L89,L277-L366` (`HavelProposalStep`, `HavelActionProposal`, `SaveProposal`, `GetProposal`, `ClaimProposal`).
  - `migrations_pg/00030_havel_copilot.sql:L38-L54` (`havel_action_proposal` schema).

## 3. Files (permitted edit scope)
- `migrations_pg/00038_havel_action_approval.sql` (new)
- `go/internal/mcp/server.go`
- `go/internal/mcp/server_test.go`
- `go/internal/mcp/mcp_test.go`
- `go/internal/web/ai/havel_copilot_handlers.go`
- `go/internal/web/ai/havel_copilot_exec.go`
- `go/internal/web/ai/havel_copilot_threads.go`
- `go/internal/web/ai/havel_copilot_exec_test.go`
- `go/internal/web/ai/havel_copilot_approval_test.go` (new)
- `go/internal/web/stays/havel_create_claim_test.go` (update test fixture to attach valid server approval)

## 4. Steps
1. **Schema migration (`migrations_pg/00038_havel_action_approval.sql`)**
   - Add Postgres-portable goose Up/Down migration extending `public.havel_action_proposal` with:
     - `revision bigint NOT NULL DEFAULT 1`
     - `canonical_digest text NOT NULL DEFAULT '' COLLATE pg_catalog."C"`
     - `approved_by_user_id bigint REFERENCES public.user_account(id) ON DELETE SET NULL`
     - `approved_at text COLLATE pg_catalog."C"`
     - `approval_expires_at text COLLATE pg_catalog."C"`
     - `approval_digest text COLLATE pg_catalog."C"`
   - Update `HavelActionProposal` in `go/internal/web/ai/havel_copilot_threads.go` to carry these fields.

2. **Remove MCP plan confirmation & keep verified proposal/status tools (`go/internal/mcp/server.go`)**
   - Remove `confirm_action_plan` from `listTools()` (`L120-L124`).
   - Update `initialize` `instructions` (`L70`) to state that MCP can read, propose (`propose_action_plan`), check status (`get_action_plan_status`), and cancel (`cancel_action_plan`), while execution requires explicit human approval in the authenticated UbyHost web session.
   - In `callTool()` (`L170-L199`), reject `confirm_action_plan` unconditionally (even when `confirm=true`) with `IsError: true` and `{"error":"mcp_confirm_disabled","message":"Action plans must be approved by the host in the UbyHost web UI"}` without touching the proposal row.
   - Add `get_action_plan_status` to `listTools()` and `callTool()` using strict JSON decoding (`DisallowUnknownFields()`) and `store.GetProposal(ctx, ownerID, proposalID)`. Return `{"error":"proposal not found"}` when nil (cross-owner or unknown ID) and return non-sensitive status fields (`id`, `status`, `revision`, `expires_at`, `approved_at`, `executed_at`, `summary`, `results`, `navigate_to`).
   - Tighten `cancel_action_plan` (`L201-L212`) to reject malformed JSON or unknown fields and require non-empty `proposal_id` before calling `store.CancelProposal(ctx, ownerID, pid)`.
   - Keep `propose_action_plan` routed through `ai.ExecuteCopilotTool` with verified `ownerID`.

3. **Allowlist action-specific editable fields (`go/internal/web/ai/havel_copilot_exec.go`)**
   - Define an explicit per-step-type editable field allowlist matching `step.Editable`:
     - `create_stay`: `date_from`, `date_to`, `summary`, `guests`, `guest_email`, `note`
     - `update_stay`: `date_from`, `date_to`, `summary`, `guests`, `guest_email`, `note`
     - `create_cleaning`: `date_from`, `start_time`, `end_time`
     - `prepare_invoice_draft`: `stay_price`, `buyer_name`, `buyer_ico`, `buyer_email`, `note`
     - All other step types: empty set (no overrides permitted).
   - Add a validation helper `ValidateAndMergeOverrides(steps []HavelProposalStep, overrides map[string]string) ([]HavelProposalStep, error)` that:
     - Parses `step_<idx>_<field>` (and unprefixed `<field>` only for `stepIdx == 0`, ignoring `_csrf`).
     - Rejects any key targeting an out-of-range step index, any target/identity key (`property_id`, `apartment_id`, `reservation_id`, `stay_id`, `cleaning_id`, `type`, `tier`, `owner_user_id`), or any key not in that step's explicit allowlist.
     - Re-runs `normalizeStepParams` on merged params while preserving canonical immutable target fields.
   - Enforce the same allowlist inside `mergeStepOverrides` (`L742-L770`) as defense in depth.

4. **Canonical approval digest and server-recorded approval binding (`go/internal/web/ai/havel_copilot_threads.go` & `havel_copilot_exec.go`)**
   - Add `CanonicalProposalDigest(ownerID int64, revision int64, steps []HavelProposalStep) (string, error)` computing a deterministic SHA-256 hex digest over `(owner_user_id, revision, ordered steps of {type, canonical sorted params})`.
   - In `SaveProposal` (`L277-L299`), set `Revision = 1` and persist `CanonicalDigest`.
   - Add `ClaimApprovedProposal(ctx, ownerID, approvingUserID int64, proposalID string, expectedRevision int64, mergedSteps []HavelProposalStep, approvalDigest string, now time.Time) (*HavelActionProposal, error)` that atomically:
     - Updates `havel_action_proposal` `WHERE id = $1 AND owner_user_id = $2 AND status = 'pending' AND revision = $3 AND expires_at >= $4`
     - Persists `steps_json` (canonicalized merged steps), `canonical_digest`, `approved_by_user_id`, `approved_at`, `approval_expires_at`, `approval_digest`, `status = 'confirmed'`, `executed_at = $4`
     - Returns `nil, nil` if 0 rows matched (already claimed, expired, wrong owner, or stale revision).
   - In `ExecuteActionProposalWithConfirm` (`L347-L399`), require a valid server-recorded approval on `p` (`p.ApprovedByUserID > 0`, `p.ApprovalDigest != ""`, non-expired `p.ApprovalExpiresAt`, and `p.ApprovalDigest == CanonicalProposalDigest(ownerID, p.Revision, p.Steps)`). Refuse execution with `approval_mismatch` / `approval_expired` / `approval_missing` if any check fails; do not re-apply unvalidated raw overrides after approval.

5. **Harden browser confirmation handler (`go/internal/web/ai/havel_copilot_handlers.go:L299-L356`)**
   - Keep `h.deps.enter(w, r)` (authenticated host session + CSRF + active entitlement check). Ensure revoked session / bad CSRF / revoked access fails with `401`/`403` before touching the proposal.
   - Cap request body to `32<<10` bytes using `http.MaxBytesReader` for BOTH JSON and form requests.
   - For `application/json`:
     - Use `dec := json.NewDecoder(...)` with `dec.DisallowUnknownFields()`.
     - Allow only `{ "overrides": map[string]string, "revision": int64 }` (empty body allowed only if `Content-Length == 0` / `io.EOF`).
     - Reject trailing JSON tokens, syntax errors, unknown fields (`400`), and `*http.MaxBytesError` (`413`).
   - For form-encoded (`application/x-www-form-urlencoded` or `multipart/form-data`):
     - Check `r.ParseForm()` error (`413` on `*http.MaxBytesError`, `400` on parse error).
     - Extract optional `revision` (validate positive int64 if provided) and collect override fields (skipping `_csrf` and `revision`).
   - Reject unsupported `Content-Type` with `415` if a non-empty body is sent.
   - Load proposal via `store.GetProposal(ctx, c.h.Account.ID, pid)` **before** claiming:
     - If not found (including cross-owner), return `404`.
     - If `status != "pending"` or expired, return `409`.
     - If caller supplied `revision` and it does not match `proposal.Revision`, return `409`.
     - Run `ValidateAndMergeOverrides(proposal.Steps, overrides)` **before** claiming; return `400` (`invalid_override`) on any disallowed/unknown field so the proposal stays `pending`.
   - Compute `approvalDigest := CanonicalProposalDigest(c.h.Account.ID, proposal.Revision, mergedSteps)` and call `ClaimApprovedProposal(...)`. If nil, return `409` (`proposal_expired_or_used`).
   - Execute using the approved canonical `proposal` (no raw unvalidated overrides passed after approval).

6. **Tests**
   - Update `go/internal/mcp/server_test.go` and `go/internal/mcp/mcp_test.go` for `confirm_action_plan` removal/rejection, `get_action_plan_status`, and strict `cancel_action_plan` parsing.
   - Add `go/internal/web/ai/havel_copilot_approval_test.go` (and extend `havel_copilot_exec_test.go`) covering every acceptance case below.

## 5. Do not touch
- `go/internal/web/inbox/*`
- `go/internal/aigateway/*`
- `go/internal/actions/*`
- `go/internal/mcp/http.go` (deferred to Brief 4)
- Feature flags, env files, deploy scripts, or `main`.

## 6. Commands
From `go/`:
```bash
go test ./internal/mcp/... ./internal/web/ai/... ./internal/web/stays/... -count=1 2>&1 | tail -30
go vet ./internal/mcp/... ./internal/web/ai/... ./internal/web/stays/... 2>&1 | tail -30
```

## 7. Acceptance
All tests in `./internal/mcp/...` and `./internal/web/ai/...` pass with 0 skipped DB tests, explicitly covering:
1. **MCP caller supplying `confirm=true`**: `confirm_action_plan` is absent from `tools/list` and direct RPC call with `{"proposal_id": ..., "confirm": true}` returns `IsError: true` (`mcp_confirm_disabled`) while leaving the proposal `pending`.
2. **Cross-owner references**: Owner B calling MCP `get_action_plan_status`, MCP `cancel_action_plan`, or browser `POST /havel/actions/{id}/confirm` on Owner A's proposal is rejected (`not found` / `404`) and Owner A's proposal remains `pending`.
3. **Malformed, oversized, and unknown browser input**: Invalid JSON, unknown JSON keys, trailing JSON garbage, oversized (>32 KiB) JSON or form body, and malformed form encoding return `400`/`413` before claiming; proposal remains `pending`.
4. **Attempted target or parameter tampering**:
   - Browser override attempting to change `property_id`, `apartment_id`, `reservation_id`, `cleaning_id`, `type`, or any non-editable field returns `400` before claiming.
   - Mutating `proposal.Steps` target or parameters after approval (digest mismatch) or passing an expired approval causes `ExecuteActionProposalWithConfirm` to refuse execution.
5. **Revoked access**: Unauthenticated session, missing/invalid CSRF token, revoked MCP token, or revoked owner entitlement returns `401`/`403` and leaves the proposal untouched.
6. **Concurrent confirmation**: Two concurrent browser `POST /havel/actions/{id}/confirm` requests for the same pending proposal result in exactly one `200` execution and one `409 Conflict`.
7. `gofmt` and `go vet` clean.

### Rollout gate
- Keep `UBYHOST_MCP_ENABLED` mutations disabled (MCP has read + propose + status + cancel only; no execution authority).
- Keep `UBYHOST_HAVEL_ACTIONS` under owner control.
- Do not enable any future MCP-triggered execution until Brief 2 (`2145`, recoverable execution) and Brief 4 (`2147`, read-only MCP pilot hardening) also pass.

### Recovery behavior
- All request parsing, CSRF/auth, ownership, revision, and override-allowlist checks execute strictly **before** `ClaimApprovedProposal`. Any rejected request leaves the proposal in `pending` so the legitimate host can fix input and retry.
- Crash/interruption recovery *after* claim is intentionally out of scope here and handled in Brief 2 (`2145`).

### Verification scope
- **Inspected**: `go/internal/mcp/server.go`, `go/internal/web/ai/havel_copilot_handlers.go`, `go/internal/web/ai/havel_copilot_exec.go`, `go/internal/web/ai/havel_copilot_threads.go`, `migrations_pg/00030_havel_copilot.sql` at `1dbdbb06085e03892eb2b6995a50790a7a78c3bd`.
- **Unverified until executor runs**: Live Postgres migration `00038` up/down, Go unit/DB tests under `go test ./internal/mcp/... ./internal/web/ai/...`, and live host UI Action Plan Card form submission fields.

## 8. Stop and ask
Stop if the host UI Action Plan Card template sends any hidden form field besides `_csrf` and the documented `step_<idx>_<field>` / unprefixed editable fields (check the template before rejecting unexpected keys).

## 9. Report
`docs/tasks/2144-report.md`.
