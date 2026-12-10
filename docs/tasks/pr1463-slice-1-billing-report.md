# PR #1463 Slice 1 report: billing lifecycle (F01, billing part of F10, F18)

Status: blocked

## Head and commits

- Head SHA worked from: `9659a8c2302495481abed02732365c1fa7e3f29e` (confirmed with `git rev-parse HEAD` on `cursor/ubyhost-ultra-autopilot`).
- Final SHA: the commit that adds this file (no code commits were made).
- Diff scope: this report only, `docs/tasks/pr1463-slice-1-billing-report.md`. No code, migration, template or test file was changed.

## Why this is blocked

The brief cannot be executed as written. Stop condition in section 8 applies ("a non-trivial change is required outside the files listed in section 2"). Two blockers and one environment gap:

### Blocker 1: the new entitlement is invisible to most PMS gates

Section 3.3 names four callers to switch to `HasActiveUltra`. The other PMS, inbox, reviews, statements and ARI gates still resolve capabilities from `billing_account` only, through `ResolveCapabilitiesAt`:

- `go/internal/session/session.go:298`
- `go/internal/hostweb/layout/layout.go:1011`
- `go/internal/web/hostweb/dashboard.go:382`
- `go/internal/web/inbox/deps.go:128`
- `go/internal/web/pmscal/handlers.go:41`
- `go/internal/web/pmsweb/channels.go:39`
- `go/internal/web/pmsweb/channels_hub.go:145`
- `go/internal/web/properties/misc.go:364`
- `go/internal/web/reviews/handlers.go:41`
- `go/internal/web/statements/handlers.go:103`
- `go/internal/web/team/handlers.go:157`

After the change, an owner whose only entitlement is an `ultra_trial` row still has `billing_account` as Core, so every one of these gates denies access. The free trial would unlock the offer but none of the features. Shipping shape (a) without touching these gates breaks the trial.

Owner decision needed, one of:

1. Extend every gate above to honour `ultra_trial` (wide change, outside section 2).
2. Keep the trial on `billing_account` and fix only the expiry flip (a different shape from the decided one).
3. Other.

### Blocker 2: the migration SQL in section 3.1 would fail

The brief's FK target `public.app_user(id)` does not exist. The schema uses `public.user_account(id)` (`migrations_pg/00001_baseline.sql`, for example `billing_account_owner_user_id_fkey`). Applying the SQL as written fails on a fresh migrate. The correct FK is `public.user_account(id)`, pending your confirmation.

### Environment gap: no PostgreSQL in this VM

`UBYHOST_TEST_DATABASE_URL` is not set. No `psql`, `pg_ctl` or `postgres` binary is on PATH, and nothing listens on 5432. Every PG test skips, so the DB acceptance criteria in section 4 cannot be verified here.

## Other deviations and open questions

- Section 6 says `-update`. The real flag is `-update-golden` (`go/internal/schema/golden_test.go:22`), run as `go test ./internal/schema/ -run TestGooseFilesMatchPython -args -update-golden`.
- Section 3.5 item 4 (simulated expiry runner): `go/internal/billingjob/apartments.go:9` and `items.go:14` import `billing`, so a test in package `billing` cannot call the billingjob `Runner` (`finishTrial`, `go/internal/billingjob/trial.go` around line 177) without an import cycle. The test belongs in `billingjob` or an external test package.
- Predicate: the brief says `trial_ends_at > today-Prague` (half-open). Core `TrialExpired` (`go/internal/billing/trial.go:45`) treats the end day as still valid. The Ultra trial would end one day earlier than the Core rule. Followed the brief; confirm.
- Longer-Core-trial preservation (`trial_pg_test.go` case 1, expects `2027-01-15`) no longer holds. The new INSERT always returns the 14-day window end. Confirm this is intended.
- Audit failure after commit: the entitlement persists and the function still returns the error (current behaviour). A retry then returns `moved=false`. Confirm this is acceptable.
- Existing trialing Ultra accounts written by the old code (`billing_account.plan='ultra'`, `status='trialing'`) still have the F01 expiry flip. The brief has no backfill step. Needs a data decision.

## Test commands (baseline on unmodified head 9659a8c)

No code was changed, so these show the head state. Last lines as run:

1. `cd go && gofmt -l .`: no output (clean).
2. `cd go && go vet ./internal/billing/... ./internal/billingjob/... ./internal/web/billing/... ./internal/web/team/... ./internal/web/properties/...`: output contained only module-download notices, no vet diagnostics. Exit code not captured.
3. `cd go && go test ./internal/billing/... -count=1 -v`: `ok github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing 0.019s`. 21 PASS, 7 SKIP (all PG or fixture-gated; `TestStartUltraTrialPreservesLongerCoreTrialAndBlocksReplayPG` is one of the skips).
4. `cd go && go test ./internal/web/billing/... -count=1`: `ok ... internal/web/billing 0.045s`.
5. `cd go && go test ./internal/web/team/... ./internal/web/properties/... -count=1`: `ok ... internal/web/team 0.010s`, `ok ... internal/web/properties 0.111s`.
6. `cd go && go test ./internal/schema/... -count=1`: `ok ... internal/schema 0.055s`.
7. `python3 scripts/migration_guard.py origin/main`: `migration guard: OK`.
8. `cd go && go test ./cmd/ubyhost-web/... -count=1`: `ok ... cmd/ubyhost-web 2.058s`.

Skip total: 7 in `internal/billing` (no PG DB). The other packages report `ok` at package level without per-test skip counts.

## Residual risks

- Blocker 1 above (all eleven gates).
- All PG acceptance criteria unverified (no DB).
- Existing trialing Ultra accounts keep the F01 expiry flip (no backfill in brief).

## Next step

Owner answers, in order: (1) gate strategy for Blocker 1, (2) FK `public.user_account(id)`, (3) predicate and longer-trial semantics, (4) backfill for existing trialing accounts. Then re-issue Slice 1 as a fresh brief with a DB available.
