# PR #1463 Slice 2 report: Leon authorization and send-time decisions

Status: review (Slice 2A, Go backend). The PG-backed tests compile and vet clean but were skipped: this sandbox has no `UBYHOST_TEST_DATABASE_URL` and no PostgreSQL binary, so they are unverified.

Slice 2B (F19: localized topic labels, `CanSuggest` in `view.go`, `i18n.json`, `inbox.tmpl`) is not in this change.

Branch: `cursor/ubyhost-ultra-autopilot`. PR #1463 stays Draft. No new PR. Nothing pushed to `main`.

## Head SHA

- In: `214313d18` (blocked report from Slice 2 turn 1).
- Out: the commit that adds this Slice 2A change. The tip after push is the one reported with it.
- Diff scope: `git show --stat <out-sha>`.

## Changes by finding

| Finding | File:lines | Change |
|---|---|---|
| F02 | `go/internal/web/inbox/correct.go:33-37` | Thread loads through `deps.loadThreadForHost`. Delegated roles outside their assigned flats get 403 for both `guide` and `suggest`. |
| F02 | `go/internal/web/inbox/correct.go:41-44` | All-flats target (no `apt_id`) calls `requireWorkspaceWideSettings` from `settings.go:72`. No new permission check. |
| F03 | `go/internal/web/inbox/store.go:101-110` | New `AutoReplyGuard` struct: captured apartment, confidence, draft text, cards, used card IDs. `ClaimAutoReplyForSend` takes it. |
| F03 | `go/internal/web/inbox/store.go` `ClaimAutoReplyForSend` body | Inside the existing advisory lock, loads the workspace and flat policy, applies `EffectiveLeonPolicy`, then requires autopilot on, the same confidence and apartment as the drafter, and `TopicReason == ""` against the current per-topic settings. Any mismatch returns `false` and no provider send happens. |
| F03 | `go/internal/web/inbox/autodraft.go` (claim call) | Builds `AutoReplyGuard` from the drafter's captured values. The drafter's decision stays advisory. |
| F09 | `go/internal/web/inbox/leon_policy_store.go` (tail) | `WithLeonPolicyTx` locks the owner's `user_account` row (`FOR UPDATE`), so all Leon policy writes for an owner serialize. `UpsertTopicOverride` and `upsertLeonTopicOverride` seed a missing flat row from the effective policy, then update only the one topic column through a fixed column map. No whole-row write. |
| F09 | `go/internal/web/inbox/leon_policy_store.go` `EffectiveLeonPolicy` | Workspace `Autopilot=false` beats any flat autopilot. Without a flat row, the workspace policy applies. |
| F10 Leon | `go/internal/web/inbox/correct.go` (both branches) | Guide card or policy write plus `logLeonCorrection` run in one transaction. Any audit failure rolls back the Guide or policy write and returns 500. |
| F10 Leon | `go/internal/web/inbox/settings.go` (save block) | Legacy level and tone (`saveLeonSettingsRow`) and the policy (`saveLeonPolicyRow`) save in one transaction when the store supports `LeonPolicyTxStore`. |

Migrations: none added. No version column was needed because the lock serializes writes. `go test ./internal/schema/...` passes with no golden change.

## Tests

Added `go/internal/web/inbox/leon_guard_test.go`:

- Unit (run, PASS): `TestEffectiveLeonPolicyWorkspaceOffBeatsFlatAutopilot`, `TestEffectiveLeonPolicyTopicOverrideNeedsWorkspaceAutopilot`.
- PG (compiled, SKIP here): `TestCorrectDelegatedRoleOutsideAssignmentPG` (F02), `TestLeonTopicOverridesDoNotStompPG` (F09 serialization), `TestLeonWorkspaceOffWinsOverConcurrentCorrectionPG` (F09 precedence), `TestLeonClaimRechecksDowngradedTopicPG` (F03 barrier, with a control claim that must win first), `TestCorrectionAuditFailureRollsBackPG` (F10, forced audit failure via a trigger).

Updated `go/internal/web/inbox/correct_pg_test.go` for the new `ClaimAutoReplyForSend` signature (two call sites, now passing `AutoReplyGuard`).

## Commands and results

Run from `go/` unless noted. Output tails are the last lines shown.

1. `gofmt -l .` : empty.
2. `go vet ./internal/web/inbox/... ./internal/web/ai/...` : exit 0.
3. `go test ./internal/web/inbox/... -count=1` : `ok`.
4. `go test ./internal/web/ai/... -count=1` : `ok`.
5. `go test ./internal/schema/... -count=1` : `ok`.
6. `go test ./cmd/ubyhost-web/... -count=1` : `ok`.
7. `go test ./internal/web/inbox/ -run 'Leon|Correct|Effective' -v -count=1` : PASS 4 (unit cases and two existing parser tests), SKIP 7 (all PG-backed, including the two existing `TestLeonPolicyUpsertInheritanceAndClaimAutoReplyPG` and `TestInboxCorrectHandlerRuntimePG`).
8. `python3 scripts/migration_guard.py origin/main` (from repo root): `migration guard: OK`.

Pass/skip totals: Go inbox package has PASS for all non-PG tests and SKIP for all PG tests. PG pass count is 0 of 9 in this sandbox.

Not run: `go test ./internal/retention/...` and the browser layout lint (brief §6 items 5 and 6). Slice 2A does not change templates, so the browser lint is Slice 2B's gate. The retention package was not in this turn's command list.

## Residual risks

- PG-backed tests are unverified. Run them with `UBYHOST_TEST_DATABASE_URL` set before merge. The trigger-based audit test and the concurrency tests depend on a real database.
- Claim topic check relies on `TopicReason` and card kinds. The control claim in the F03 test is the guard: if `wifi` kind does not map to `wifi_checkin`, the control fails and the test points at that mapping.
- Assignment at claim time compares the thread's effective apartment with the apartment the drafter captured (`t.ApartmentID`). If `t.ApartmentID` ever differs from the claim's `effectiveThreadApartmentExpr`, autopilot will fail closed (no send). The existing autopilot PG test will show that.
- A flat row seeded from the workspace copies workspace values at seed time. Later workspace changes to confidence or quiet hours do not reach that flat. Workspace shutdown is still handled by `EffectiveLeonPolicy`.
- Settings save falls back to the two-call non-atomic path when the store does not implement `LeonPolicyTxStore` (test fakes only; PG store is atomic).
- No idempotency on repeated correction submits. The brief's idempotency option needed a unique key or migration; not added in this slice.
- Other whole-row writers of `leon_autonomy_policy` (for example `SaveLeonPolicy` from settings with a full form) still exist and are not part of F09's per-topic path.
- `teach.go` calls `SaveGuideCard` outside the transaction. It is not on the Correct & teach path and is untouched.

## Deviations

1. The brief asked for `EffectiveLevel` returning `ai.LeonLevel`. That type does not exist. Implemented as `EffectiveLeonPolicy(workspace, flat, hasFlat) ai.LeonAutonomyPolicy`.
2. The brief asked for `UpsertTopicOverride` with a version column or migration. Used the user_account row lock and a single-column update instead, so no migration `00047` was added.
3. The brief asked for an idempotency key on corrections. Not implemented (see residual risks).
4. New test file `leon_guard_test.go` rather than adding cases only to `correct_pg_test.go`.
5. The F19 `view.go` change is Slice 2B and not included here.
