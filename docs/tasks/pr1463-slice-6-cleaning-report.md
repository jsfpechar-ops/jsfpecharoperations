# PR #1463 Round 3 slice 6: cleaning report (T09 + T10)

Status: blocked. Code for T09 and T10 is pushed. Three of the four required PG tests are not written, and no PG test ran (no `UBYHOST_TEST_DATABASE_URL` on this VM).

Code head: `12262a25f67c5f2c020eed71bed7aec9a1c23c15` on `cursor/ubyhost-ultra-autopilot`, on top of `3b617faa2`. PR #1463 stays Draft. No new PR.

## Changed files

- `go/internal/web/cleaning/host_events.go`: `saveEvent` update branch runs in one transaction. It takes `FOR UPDATE` on the `cleaning_event` row, runs the UPDATE, runs `resetMovedTurnoverSQL` when the date OR `apartment_id` changed, then commits. Cleaner taps lock the same row first, so they serialize with the save.
- `go/internal/web/cleaning/model.go`: the reconcile `reset_turnover` CTE predicate is now `(ce.scheduled_date <> s.date_to OR ce.apartment_id <> s.apartment_id)`. Still one CTE, so the SQL budget is unchanged.
- `go/internal/web/cleaning/turnover.go`: new `TurnoverOnDateWithNote` returns state, note and reported-at from one event. `TurnoverOnDate` is now a thin wrapper.
- `go/internal/web/inbox/stay_context.go`: `loadCleanerIssueNote` calls `TurnoverOnDateWithNote`. The INNER JOIN query is gone.
- `go/internal/web/cleaning/turnover_single_event_test.go` (new): `TestTurnoverOnDateWithNoteReturnsSameEventPG`. It is a PG test and skips here.

Diff: 5 files, +90 / -27.

## Commands and results

- `gofmt -l` on cleaning and inbox: clean.
- `go vet` on cleaning and inbox: clean.
- `go test ./internal/web/cleaning/... ./internal/web/inbox/... -count=1 -v`: 58 PASS, 60 SKIP, 0 FAIL. The SKIPs are PG tests with no DB URL, including the new one. Both packages `ok`.
- `python3 scripts/context_lint.py`: OK.
- `python3 scripts/migration_guard.py origin/main`: OK.

## Not done (left for next session)

1. `TestSaveEventMovedDateAtomicallyResetsTurnoverPG`: not written. The brief's rollback-injection idea does not work as written, because `resetMovedTurnoverSQL` is a const and cannot be stubbed. A PG trigger that raises on `cleaner_turnover_state` would work.
2. `TestSaveEventSameDayUnitMoveResetsTurnoverPG`: not written.
3. `TestReconcileResetsTurnoverOnSameDayUnitMovePG`: not written.
4. No PG test has run. Run `go test ./internal/web/cleaning/ -run 'WithNote|Reset|SaveEvent' -count=1` with `UBYHOST_TEST_DATABASE_URL` set.

## Open concerns

- The reconcile reset CTE still requires `ce.overridden = 0`. The sibling UPDATE does not require it, so an overridden event that moves apartment keeps its old turnover state. The brief kept the predicate, so I did not change it. Needs an owner or orchestrator decision.
- `saveEvent` reset now also fires on an apartment-only move. `existing.Source != nil` already blocks apartment moves on source-linked events, so that case is not reachable.
