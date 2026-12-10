# PR #1463 Round 3, slice 1 report (T01 + T06)

Status: blocked

Base: `f5ed77af095661ce3867e977977001815a1ca3f9` on `cursor/ubyhost-ultra-autopilot`. Brief: `internal/pr1463-round3/slice-1-billing-recovery-and-place-atomicity.md` (in the Project store).

## Files changed

- `go/internal/billingjob/account.go`: `trial_pending` job-side transitions now include `active`. `setStatus` delegates to a new `setStatusTx(ctx, tx, owner, next) (old, moved, err)` that runs the same advisory lock and transition check inside the caller's transaction. The audit row is still written after commit.
- `go/internal/billingjob/trial.go`: `recoverStrandedUltraOrders` now selects without the `period_start IS NULL` filter. Each owner goes through `activateStrandedUltra`, one transaction: advisory lock, re-check, status flip to `active`, period write (only if none is stored), commit, then audit. Invoice issue and send run after commit.
- `go/internal/billing/order.go`: `Place` runs in one transaction. It takes the advisory lock, re-reads the account, re-applies the `Orderable` and whitelabel guards, writes plan/buyer, audit, and for immediate-paid writes period, status and audit in the same tx. Commit, then `IssueForPeriod` and `Send`.
- `go/internal/billingjob/trial_recovery_pg_test.go` (new): `TestRecoverStrandedUltraOrdersPG` with three subtests (activates once, keeps stored period, skips missing interval).
- `docs/tasks/pr1463-slice-1-billing-recovery-report.md` (this file).

## Commands and results

- `gofmt -l ./internal/billing ./internal/billingjob`: no output.
- `go vet ./internal/billing/... ./internal/billingjob/...`: exit 0.
- `go test ./internal/billing/... ./internal/billingjob/... -count=1 -v`: both packages `ok`. 30 top-level PASS, 13 SKIP. All 13 skips are PG-gated (`UBYHOST_TEST_DATABASE_URL` not set in this environment).
- `go test ./internal/billing/... -run TestPlace`: `ok`, 2 SKIP (PG).
- `go test ./internal/billingjob/... -run TestRecover`: `ok`, 1 SKIP (PG).
- `python3 scripts/context_lint.py`: OK.
- `python3 scripts/migration_guard.py origin/main`: OK.

No PG test ran. The T01 and T06 behaviour is compiled but unverified against Postgres.

## Deviations from the brief

1. **Brief names that do not exist in the tree.** `pms_invoice` is `platform_invoice`. `mail_notify` is `email_outbox` (dedupe key `idempotency_key`). `Runner.Invoicer` is a concrete `*Invoicer`, so the brief's `stubInvoicer` does not fit. The new test uses the real invoicer.
2. **Period filter.** The brief's goal and inner re-check require `period_start IS NULL`, but its test 3 requires recovering rows that already have a period. I followed test 3. A stored period is kept and reused, so `IssueForPeriod` returns the existing invoice rather than billing a second period.
3. **`setStatusTx` signature.** It returns the old status and the moved flag. It takes no actor, since the caller writes the audit.
4. **Place audit.** The status audit now runs inside the Place transaction, not after it. Outcome is the same.
5. **Test file.** New file `trial_recovery_pg_test.go`, not an addition to `trial_pg_test.go`.

## Not implemented: needs an orchestrator decision

**A. Place send failure: return value (brief step 4 vs existing test).** The brief says a post-commit `Send` failure should return `PlaceResult{Starts:"now", …}` with a nil error. The existing `TestPlaceSendFailureKeepsOrder` (`go/internal/billing/engine_test.go:611`) asserts `err.Error() == "mail down"`. I kept the error return, so the existing test contract holds. The brief's test 6 (expects nil error) is not written. Which contract should win?

**B. Step 5, `recoverUnsentInvoices` (not implemented).** Selecting every non-voided `kind='invoice'` platform invoice with no `billing-invoice-<id>` outbox row would re-enqueue billing mail for any historical invoice that was mailed by another path (for example Python-era invoices). It would also re-run every pass for invoices where `Send` skips (mail disabled, no recipient). Needs a bounded window or a migration-era cutoff before it can ship. Brief tests 4 and 6-recovery-half depend on it and are not written.

**C. Brief test 5 (concurrent Place).** Not written. Advisory lock plus re-read should serialise it, but that is unverified.

## Owner or orchestrator steps

- Run the PG tests with `UBYHOST_TEST_DATABASE_URL` set: `cd go && go test ./internal/billing/... ./internal/billingjob/... -count=1 -v 2>&1 | tail -30`.
- Decide items A and B above before the next slice.
