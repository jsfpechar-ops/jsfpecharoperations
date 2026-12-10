# PR #1463 Round 3 slice 5: Leon confidence inheritance (T07) and 00049 down fix (T08)

Status: review

## Changes

- T07: a flat seeded from a workspace stores `confidence = 'inherit'` (`inheritingFlatSeed`). `EffectiveLeonPolicy` takes the workspace confidence when the flat value is `inherit` or empty. An explicit flat confidence still persists.
- T08: migration `00049_leon_policy_topic_inherit.sql` now also allows `confidence = 'inherit'` in its Up. Its Down gives every flat `'inherit'` value a safe fallback when no workspace row matches: `'suggest'` for topics, `'strict'` for confidence. The CHECK constraints are re-added after the fallback UPDATEs.
- Golden: `go/internal/schema/testdata/goose_statements_golden.json` has a new hash entry for 00049. `-update-golden` only adds missing files, so the 00049 entry was removed first and then regenerated.

## Rationale

- `inherit` is PG-only. `ai.LeonConfidenceInherit` is an untyped string constant because `ai.LeonAutonomyPolicy.Confidence` is a plain `string`. The policy form (`leon_policy_form.go`) accepts only `strict` and `balanced`, so the sentinel cannot be picked in the UI. The workspace settings form renders workspace policy, not the flat row.
- No new migration file was needed: `confidence` already exists on `leon_autonomy_policy` (00044).

## Tests

- `go test ./internal/web/ai/...` ok.
- `go test ./internal/schema/...` ok (PG tests skipped, no `UBYHOST_TEST_DATABASE_URL`).
- New unit tests in `go/internal/web/inbox/leon_guard_test.go`: `TestEffectiveLeonPolicyWorkspaceConfidenceReachesInheritingFlat`, `TestEffectiveLeonPolicyExplicitFlatConfidencePersists`, `TestInheritingFlatSeedMarksConfidenceInherit`.
- New PG test `TestMigration00049DownHandlesFlatWithoutWorkspaceRowPG` in `go/internal/web/inbox/leon_policy_migration_pg_test.go`. It runs the Down section in a rolled-back transaction. NOT RUN: no PostgreSQL in this environment.

## Gates

- `gofmt -l` clean, `go vet` clean on inbox, ai and schema.
- `python3 scripts/context_lint.py`: OK.
- `python3 scripts/migration_guard.py origin/main`: OK.

## Open

- PG test and the 00049 Up/Down path are unverified against a live database.
