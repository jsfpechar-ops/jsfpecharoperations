# PR #1463 Slice 5A report: cleaner turnover lock and share window (F06, F11)

Status: review (5A only; 5B for F14 and F16 plus browser gate and screenshots is next turn). PR #1463 stays draft.

## Head

- In: `a77d6f9f4` (brief's `9659a8c23` is an ancestor of it).
- Out: this commit on `cursor/ubyhost-ultra-autopilot`.
- `git diff --stat`: 3 files, 98 insertions, 13 deletions (`shared_turnover.go`, `turnover.go`, `turnover_test.go`).

## Source anchors

- F06, `go/internal/web/cleaning/turnover.go` `SetTurnover`: transaction opens first; parent `cleaning_event` row locked with `FOR UPDATE` and rechecked for `state='scheduled'`, apartment scope, and the edit window in the same tx; child `cleaner_turnover_state` read `FOR UPDATE` as before.
- F11, `go/internal/web/cleaning/shared_turnover.go` `turnoverEditWindow`: Prague `today` through `today+7` (end exclusive, +8). Used by `cleanerCard` (GET) and by `SetTurnover` (POST) SQL.
- F11 entry point: `cmd/ubyhost-web/register_web_cleaning.go:23` still registers `GET /cleaning/shared/{token}/schedule`. `handler.go` not edited.

## Tests

- `gofmt -l .` -> empty.
- `go vet ./internal/web/cleaning/...` -> empty. `go vet ./internal/web/inbox/...` -> empty (inbox calls `SetTurnover`, signature unchanged).
- `go test ./internal/web/cleaning/... ./cmd/ubyhost-web/... -count=1` -> `ok` for both packages.
- `python3 scripts/migration_guard.py origin/main` -> `migration guard: OK`.
- New PG tests: `TestSetTurnoverRejectsEventOutsideEditWindow`, `TestSetTurnoverConcurrentFirstTapsWriteOnce`. Both compile and run, but they SKIP here (see Residual risks).
- Pass/skip totals: Go unit tests pass; PG-backed tests in cleaning: 3 skipped (`UBYHOST_TEST_DATABASE_URL is not set`), 0 run.

## Residual risks

- No Postgres in this sandbox. The new F06 and F11 PG tests and the existing `TestCleanerCardAndTurnoverFlow` were not executed. They must run in CI or against a PG URL before this is treated as verified.
- Concurrency fix is not proven under load; the test asserts one transition and revision 1 only when PG is available.
- Browser layout gate and screenshots deferred to Slice 5B, per the user's split.

## Deviations

- Brief said `event_date`; the schema column is `scheduled_date` (text, ISO date). Used `scheduled_date`.
- Brief asked for migration `00049_cleaner_turnover_revision.sql`. Not needed: `migrations_pg/00046_cleaner_turnover_state.sql` already has `revision bigint NOT NULL DEFAULT 1`. No migration added.
- F06 409 not implemented. The brief's "later caller gets a user-visible 409" needs the client to send the revision it saw. That needs a hidden `revision` input in `cleaner_card.html`, which belongs to 5B with the template and screenshots. Until then a losing concurrent tap is a no-op: one transition, no lost update, redirect shows "saved" with the committed state.
- F11 behaviour change: the GET card now also drops scheduled cleanings dated before today. Before, it listed any cleaning dated on or before today+7. The brief asked for one shared window, so this follows it. Owner should confirm.
- `handler.go` was not edited: the schedule route is still registered (see anchors).

## Open questions

- Confirm the past-date behaviour change above.
- Confirm whether the revision-based 409 should ship in 5B (template change) or be dropped in favour of the no-op behaviour.

## Screenshots

- None in 5A (no template or layout change). 390 / 768 / 1280 captures for `/cleaning` and the shell go with 5B.

## Owner steps left

- Run the PG-backed cleaning tests in CI (or with `UBYHOST_TEST_DATABASE_URL`) before merge.
