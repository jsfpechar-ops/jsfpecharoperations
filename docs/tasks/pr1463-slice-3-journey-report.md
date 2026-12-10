# PR #1463 slice 3 report: journey rollout and schema rollback (F04, F07, F08, F15)

Status: review

## Head

- In: `b9e7f60da` (matches `origin/cursor/ubyhost-ultra-autopilot`). The brief's "target head 9659a8c" is superseded by the owner's instruction.
- Code commit: `046ead35d`. This report is committed on top of it; the branch tip is the report commit.
- Diff stat (`git diff --stat HEAD~1 HEAD`, code commit):
  - `go/internal/pms/journey.go` (+170/-)
  - `go/internal/pms/journey_pg_test.go` (+43)
  - `go/internal/pms/journey_stages_pg_test.go` (+148)
  - `migrations_pg/00045_pms_journey_stage_kinds.sql` (+36)
  - 358 insertions, 39 deletions.
- Not touched: `register_pms.go` (zero value keeps expanded stages off), `goose_statements_golden.json`, `stay_context.go`, `channex/health.go`.

## Source anchors

- F04 consent flag: `go/internal/pms/journey.go` `JourneyRunner.ExpandedStages` (struct) and the `if !j.ExpandedStages` return before the stage sweeps in `ProcessPendingJourneys`.
- F04 no default-to-issued: `journeyStayCandidatesSQL` (the `door_code` latest-row `= 'issued'` predicate) and `queryAccessReadyCandidates`. The old `COALESCE(..., 'issued')` is gone.
- F04 send-time revalidation: `sendOne` (the `isExpandedJourneyKind` block after the claim INSERT) calls `revalidateReady`. On failure the claim stays in `sending`, no provider call is made, and `pms_access_ready_blocked` is raised.
- F07 Prague windows: `pragueLoc`, `journeyMorningOpen` (07:00 to 11:00), `journeyBeforeCheckout` (11:00), and `journeyStayWindowOpen`. The `ProcessPendingJourneys` date strings are now `local := nowAt.In(pragueLoc)`.
- F08 suppression: `queryReminderCandidates`, the `wm.state <> 'failed'` predicate. Helpers `isConfirmedDelivered` and `isConfirmedFailure`. Exception `pms_welcome_failed_recovery` is raised in `sendOne` on a definitive failure.
- F15: `migrations_pg/00045_pms_journey_stage_kinds.sql`, the `-- +goose Down` section.

## Exact test commands and last lines

Environment: local PostgreSQL 16 (apt) on localhost, `UBYHOST_TEST_DATABASE_URL` set. No real OTA, SMS or email. Fake transport only.

1. `cd go && gofmt -l . 2>&1 | tail -30`: empty output.
2. `cd go && go vet ./internal/pms/... ./internal/web/inbox/... 2>&1 | tail -30`: no vet findings (only module download lines).
3. `cd go && go test ./internal/pms/... -count=1 2>&1 | tail -30`: `ok .../internal/pms 11.823s`, `ok .../internal/pms/channex`. Journey tests all PASS, including the 9 new or changed ones (`TestJourneyStayWindowsUsePragueLocalDates`, `TestJourneyExpandedStagesOffByDefaultPG`, `TestJourneyFailedWelcomeLeavesSameDayReminderEligiblePG`, `TestJourneyRollbackRelabelsStageRowsWithoutDeletingPG`, and the changed access-ready, checkout and link tests).
4. `cd go && go test ./internal/schema/... -count=1 2>&1 | tail -30`: `ok .../internal/schema 1.260s`.
5. `python3 scripts/migration_guard.py origin/main 2>&1 | tail -30`: `migration guard: OK`, exit 0.
6. `cd go && go test ./cmd/ubyhost-web/... -count=1 2>&1 | tail -30`: `ok .../cmd/ubyhost-web 3.817s`.
7. `cd go && go test ./internal/{ubyport,calendar,mail,hostweb}/... -count=1 2>&1 | tail -30`: all `ok` (ubyport 44.062s, calendar 12.012s, mail 5.105s, hostweb and hostweb/layout ok).

Pass and skip totals: no FAIL in any package. I did not capture a full `-v` skip count across the packages, so I cannot give an exact skip total. With the test DB set, `pmsTestPool` does not skip.

## F15 policy

Policy: preserve rows, relabel where the CHECK requires it, never delete.

- `stay_event`: the five `ota_*_sent` rows are relabelled to `invited`, the nearest legacy stage. The original stage survives in `meta_json.kind`. The `stay_event_stage_check` is then reinstated.
- `pms_journey_message`: the kind CHECK is reinstated only when zero rows use the expanded kinds. If any do, the wider CHECK is kept and a `RAISE NOTICE` prints the count.

Why: relabelling a kind (for example `access_ready` to `reminder_24h`) collides with `UNIQUE(reservation_id, kind)` on the same reservation, and deleting breaks the locked decision. The brief's listed targets (`ota_reminder_sent`, `reminder_24h`) are not in the legacy CHECK lists, so they cannot be used.

The Down section covers the five `ota_*` stages, including `ota_welcome_sent` and `ota_reminder_sent`, which the pre-00045 CHECK also lacks.

## Deviations and open questions

1. **F04 consent shape.** No workspace consent column exists. I used the brief's option 2: `JourneyRunner.ExpandedStages` (zero value `false`, not set in `register_pms.go`). There is no env allowlist for journeys in the repo. The three expanded stages are therefore off everywhere until a per-workspace flag is built. They also still require `pm.auto_welcome_enabled`. Owner decision: add a per-workspace column in a later slice.
2. **F04 lock predicate.** `door_code` has no `exists` or `issued_at` columns. I used the latest row's `state = 'issued'`. The rule applies to all three expanded stages, as the brief literally says. Checkout and post-stay sends now also need an issued lock row.
3. **F04 revalidation helper.** I did not reuse `stay_context.go`. `web/inbox` imports `pms` (`autodraft.go`), so `pms` cannot import it back. `revalidateReady` is a SQL check inside `journey.go` that repeats the same predicates.
4. **F07 helper.** No shared Prague location helper is exported from `pms`. `ubyport`'s zone helper is unexported. I added `pragueLoc` in `journey.go` with `_ "time/tzdata"`. Per-property check-in and checkout overrides are not applied, because the journey code does not read them today.
5. **F08 predicate.** The brief's §3.3 says ambiguous outcomes still suppress. Its acceptance line says "accepts `ota_welcome_sent` only". Both cannot hold. I suppress on any state except `failed` (`sent`, `sending`, `unknown_outcome`). Owner call if the literal reading is wanted.
6. **Test expectation change.** `TestJourneyRunnerWelcomeReminderIdempotencyAndGatingPG` expected a no-code `access_ready` for `res3`. F04 removes that default, so the expected total is now 4 (was 5). The test's `runner` does not enable expanded stages, so that is the correct baseline.
7. **Golden file.** `goose_statements_golden.json` was not edited or regenerated. `go test ./internal/schema/...` passes unchanged, and I did not check whether the golden records the 00045 SQL content. Residual risk until the owner or a later slice confirms it.
8. **Local DB.** I installed PostgreSQL 16 locally to run the PG tests. Nothing about it is committed.
9. **Tool budget.** This run used the 25-call cap in brief §8, so no further checks were run.

## Residual risks

- Expanded stages cannot send until a flag is turned on. That is the intended safe default, but it means no access-ready, checkout or post-stay messages go out.
- Rollback leaves `stay_event` rows labelled `invited`, which conflates journey sends with the guest-invite stage. Audit detail is in `meta_json`.
- After a rollback with expanded-kind rows, `pms_journey_message_kind_check` stays wide.
- `revalidateReady` leaves a claim in `sending` on failure. Operator recovery is needed; no automatic retry.
- Any other consent read that still uses `auto_welcome_enabled` is the welcome and reminder path. It is unchanged here.

Status: review. No new PR. PR #1463 stays draft. Nothing was pushed to `main`.
