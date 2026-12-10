# PR #1463 Round 3, slice 2 (T02): Ultra trial guard report

Status: review. Draft PR #1463 stays draft; no new PR opened.

Branch `cursor/ubyhost-ultra-autopilot`, head `c978b6867` (code commit `d4db11605` rebased onto remote `a29566dfe`, a test-seed fix from another commit).

## Owner decisions applied

- Trialing Standard/Max, choosing Ultra: option 2, `immediate_paid_forfeit_trial`. Paid Ultra starts today; the rest of the free trial is forfeit; no pro-ration. Options 1 and 3 and pro-ration are not implemented.
- Legacy `plan='ultra', status='trialing'` rows: policy 1a, `reconcile_downgrade`. Each row goes to its last paid plan from a `billing_order` audit row (standard or max), else `standard`. The trial is kept. Policies 1b and 1c are not implemented.

## Changes

- `go/internal/billing/order.go`: `Place` treats `plan='ultra'` on `trialing` like `trial_pending` (immediate paid). It clears `trial_started_at` and `trial_ends_at` in the same transaction before the period update. The `Place` doc comment says so.
- `go/internal/billingjob/trial.go`:
  - `reconcileLegacyUltraTrials` runs each `runTrial` pass. It is idempotent because matched rows stop matching.
  - `recoverUnsentInvoices` runs each pass when `MailEnabled()`. It selects `kind='invoice'`, `voided=0`, `owner_user_id` not null, `created_at >= now-7d`, and no `email_outbox` row with key `billing-invoice-<id>`. It calls `Invoicer.Send` for each.
- `go/internal/billing/order_test.go`: `TestPlaceUltraOnTrialingActivatesImmediatelyPG`, `TestPlaceConcurrentUltraOrdersIssueOneInvoicePG` (PG-gated). A `countingInvoiceStub` uses atomics.
- `go/internal/billingjob/trial_unsent_pg_test.go` (new): `TestReconcileLegacyUltraTrialingPG`, `TestRecoverUnsentInvoicesPG` (PG-gated).
- `docs/context/decisions.md`: one `[billing]` line pointing here.

Slice 1 `Place` send-failure behaviour is unchanged: `Send` error is still returned after commit, so `TestPlaceSendFailureKeepsOrder` keeps its expectations. An unsent invoice is now re-queued by `recoverUnsentInvoices` within 7 days.

## Deviations from the brief

- The brief's trial-field clear was a separate pool `UPDATE`. I put it inside the `Place` transaction.
- `created_at` is TEXT (`YYYY-MM-DDTHH:MM:SS+00:00`), so `created_at >= NOW() - INTERVAL '7 days'` would not compile as written. The cutoff is computed in Go in the same format and compared as text.
- The recovery is limited to `kind='invoice'` and `voided=0`. Voided and non-invoice rows are not re-mailed.

## Tests

- `gofmt -l` on the three packages: clean.
- `go vet ./internal/billing/... ./internal/billingjob/... ./internal/web/billing/...`: exit 0.
- `go test -v -count=1 ./internal/billing/... ./internal/billingjob/... ./internal/web/billing/...`: exit 0. PASS 81, FAIL 0, SKIP 40.
- All new PG tests and `TestPlaceSendFailureKeepsOrder` SKIP here. No PostgreSQL is available in this environment (`UBYHOST_TEST_DATABASE_URL` unset).
- `python3 scripts/context_lint.py`: OK.
- `python3 scripts/migration_guard.py origin/main`: OK.

## Unverified

- Every PG test above is unverified. CI with PostgreSQL must run them.
- Not covered: `Place` commits the period, then `IssueForPeriod` fails. That leaves an active period with no invoice, and the recovery pass does not see it. This needs its own slice.
- `recoverUnsentInvoices` retries invoices whose recipient is missing on each pass for up to 7 days. `Send` returns nil in that case, so it logs nothing.

## Diff stat (code commit vs its parent)

```
docs/context/decisions.md                      |   1 +
go/internal/billing/order.go                   |  13 ++-
go/internal/billing/order_test.go              | 114 +++
go/internal/billingjob/trial.go                |  80 +++
go/internal/billingjob/trial_unsent_pg_test.go | 126 +++
```
