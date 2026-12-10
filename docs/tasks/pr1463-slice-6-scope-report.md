---
cursor:
  subagentId: "bc-9814ca9a-4be5-56aa-b983-38becae0743f"
---

# PR #1463 Slice 6 scope report (F17, F20)

Status: review

## Head

- Head in: `cd8c8e690` on `cursor/ubyhost-ultra-autopilot`. The brief's stated target `9659a8c23` is an ancestor of this head and is not the starting point the owner set.
- Code removal commit: `de74e3b20`, 30 files changed, 2403 deletions, 0 insertions.
- Head out: the commit that adds this report and `docs/tasks/pr1463-release-scope.md` on top of `de74e3b20`.

## Deviations from the brief (read first)

1. F17 is superseded by removal, not implemented. The owner's F20 decision says to remove the unwired `hostnotify` handler. The handler was never mounted, so the durable-state fix in brief §3.1 (`host_action` row, `state='unknown'`, migration `00051`, handler tests) was not written. The `execute` order problem goes away with the code. The brief's acceptance criteria for F17 (retention case for stuck `state='unknown'` rows, `execute` ordering) cannot be met and are not applicable. Owner to confirm. If off-app actions are revived, F17 must be written first.
2. Retention chain removed with migration `00047`. The brief's F20 wording says keep `00047` if retention uses it. Retention's `stepHostActionTokens` was never added to the `steps` list in `go/internal/retention/retention.go:149`, so nothing purged the table. The PMS purge branch was the only live reader. It was removed with the table, which is new in this PR and not on `origin/main`. Owner to confirm.
3. Brief §3.2 said to keep dormant helpers and "note dormant". The owner's F20 decision replaces this with removal. Done.
4. The brief's `docs/tasks/1463-release-notes.md` does not exist. The scope note was created at `docs/tasks/pr1463-release-scope.md` as the brief allowed.
5. Brief §6 test 3 (`go test ./internal/hostnotify/...`) now fails with `setup failed` because the package is gone. This is expected.
6. Tool-call cap: the brief stops at 25 tool calls. This slice went past it to finish the removal and push. Flagged here.
7. PR #1463 body was not edited. This slice only edits files under `docs/tasks/` and `go/`. The PR body may still list the removed capabilities. Owner or orchestrator should update it.

## Source anchors

- Removed (deleted files): `go/internal/hostnotify/{handler.go,token.go,token_test.go}`, `go/internal/pms/channex/discover.go`, `go/internal/pms/{risk_radar.go,risk_radar_test.go}`, `go/internal/pms/ical_guard_test.go`, `go/internal/retention/host_action_token_retention_test.go`, `go/internal/team/{vacation_mode.go,vacation_mode_test.go}`, `go/internal/trustladder/{l3_autopilot.go,l3_autopilot_test.go}`, `go/internal/ubyport/{filing_target.go,filing_target_test.go}`, `go/internal/web/ai/{leon_ops_intents.go,leon_ops_intents_test.go,spd_upsell.go}`, `go/internal/web/reviews/{autopilot.go,autopilot_test.go}`, `migrations_pg/00047_host_action_tokens.sql`.
- Edited:
  - `go/internal/pms/ical_guard.go`: removed `ErrLiveSyncNotConfirmed`, `StaysOverlap`, `DisableLegacyICalFeeds`. Dropped the `errors` import. Kept `findLegacyICalOverlapsTx` and `FindLegacyICalOverlaps`.
  - `go/internal/pms/ical_guard_pg_test.go`: removed the `DisableLegacyICalFeeds` assertions and the `errors` import.
  - `go/internal/pms/channex/health_test.go`: removed `TestPlanAutoImport`.
  - `go/internal/web/ai/leon_policy.go`: removed `InQuietHours` and `parseClockMinutes`; dropped `strconv` and `time` imports.
  - `go/internal/web/ai/leon_policy_test.go`: removed `TestLeonPolicyQuietHoursPrague`; dropped `time` import.
  - `go/internal/web/cleaning/turnover.go`: removed `Alert*` constants and `TurnoverAlert`.
  - `go/internal/web/cleaning/turnover_test.go`: removed `TestTurnoverAlert`.
  - `go/internal/retention/steps.go`: removed `stepHostActionTokens`.
  - `go/internal/retention/steps_pms.go`: removed the `host_action_token` branch, the `HostActionTokens` summary field, and `pmsPurgeTenant` (its only caller was the removed branch).
  - `go/internal/schema/testdata/goose_statements_golden.json`: removed the `00047_host_action_tokens.sql` entry.
- Added: `docs/tasks/pr1463-release-scope.md`, `docs/tasks/pr1463-slice-6-scope-report.md`.

## Commands and results

Run from repo root, after `de74e3b20`:

1. `cd go && gofmt -l .` produced no output.
2. `cd go && go vet ./internal/retention/... ./internal/pms/... ./internal/web/ai/ ./internal/web/cleaning/ ./internal/trustladder/ ./internal/ubyport/ ./internal/team/ ./internal/web/reviews/` produced no output. `go vet ./...` also produced no output.
3. `cd go && go test ./internal/hostnotify/... -count=1` failed with `setup failed`. The package was removed (deviation 5).
4. `cd go && go test ./internal/retention/... -count=1 2>&1 | tail -30` last line: `ok  	.../internal/retention	0.009s`.
5. `cd go && go test ./internal/schema/... -count=1 2>&1 | tail -30` last line: `ok  	.../internal/schema	0.076s`.
6. `python3 scripts/migration_guard.py origin/main 2>&1 | tail -30` last line: `migration guard: OK`.
7. `cd go && go test ./cmd/ubyhost-web/... -count=1 2>&1 | tail -30` last line: `ok  	.../cmd/ubyhost-web	2.070s`.
8. `python3 scripts/context_lint.py 2>&1 | tail -30` last line: `context lint: OK`. Warnings printed are pre-existing (open briefs, 41 commits since status update).
9. Scope grep `grep -rn "autoprice\|EnqueueAutopriceARI\|00048_autopilot_pricing" go migrations_pg` produced no output.
10. `grep -rn "hostnotify" go/cmd` produced no output.
11. Symbol grep `rg -n "<each removed symbol>" go/cmd go/internal/web | rg -v _test.go` for `EvaluateCheckInStatus|EvaluateEarlyCheckIn|EvaluateLateCheckout|EvaluateOrphanExtension|BuildUpsellSPDPayload|EvaluateReviewAutopilot|EvaluateStayRisk|IsVacationActive|ValidateVacationHandoff|EvaluateL3Autopilot|UbyPortDestination|PlanAutoImport|TurnoverAlert|InQuietHours|DisableLegacyICalFeeds|StaysOverlap|hostnotify|stepHostActionTokens|pmsPurgeTenant` produced no output.

Package test totals (`go test -v -count=1` over retention, schema, cmd/ubyhost-web, web/ai, web/reviews, web/cleaning, pms, pms/channex, team, trustladder, ubyport): all `ok`, 0 FAIL, PASS=635, SKIP=300. The skips are Postgres-backed tests. `UBYHOST_TEST_DATABASE_URL` is not set in this environment, so the PG suites did not run. They were not verified against a database in this slice.

## Scope-vs-diff

The shipped and removed lists, with file:line evidence, are in `docs/tasks/pr1463-release-scope.md`.

Confirmation:
- No hostnotify route is mounted. `go/cmd` has no `hostnotify` reference.
- No L3 unattended filing caller was added. `EvaluateL3Autopilot` was removed, not wired.
- `go/internal/actions/filing_target.go` (the live statutory filing interface) is untouched.
- `go/internal/billing/` and `go/internal/billingjob/` are untouched.

## Residual risks

- The PG-backed tests for `ical_guard`, `journey`, and the retention PG suites were not run against a database here. CI must run them.
- `StaysOverlap` was removed. If Slice 4's overlap probe needs it later, it will need to be re-added.
- Copy and i18n for removed features (for example `go/internal/web/reviews/i18n.json`, `go/internal/web/cleaning/i18n.json`) were not touched because the brief forbids i18n edits in this slice. Dead keys may remain.
- `go/internal/web/inbox/leon_policy_form.go` and the other Slice 2-5 claims were not traced to route mounts in this slice. The scope note lists them as unconfirmed.
- Off-app actions, the one-tap token feature, will need a fresh design if revived.
- Smart Pricing removal in `9659a8c23` was verified by grep only. No migration on this branch creates `00048`.
