# PR #1463 Slice 1 report: billing lifecycle (F01, billing part of F10, F18)

Status: review (open questions below; no database available, so PG tests did not run)

## Head and commits

- Starting head for this pass: `4f3e2e960` (blocked report on top of `9659a8c23`).
- Code commit: `dfd946b0c` (`fix(billing): drop Ultra trial, standard-only trial start, date-aware PMS gates`).
- Final head: the commit that adds this report, on `cursor/ubyhost-ultra-autopilot`. Pushed with `origin HEAD:cursor/ubyhost-ultra-autopilot`. No push to `main`, no new PR, PR #1463 stays draft.

## Scope decided by owner

No Ultra trial and no Max trial. Free trials apply only to standard UbyHost. No new migration (no `ultra_trial` table).

## Diff scope (`git show --stat dfd946b0c`, 20 files, +206 / -260)

Removed Ultra trial:
- `go/internal/billing/trial.go`: `StartUltraTrial`, `StartUltraTrialWithEnd`, `UltraTrialWindow`, `UltraTrialOffered`, `HasUsedUltraTrial`, `UltraTrialDays`. Kept `TrialExpired`, `ResolveCapabilitiesAt`, and their helpers.
- `go/internal/billing/trial_pg_test.go`: deleted.
- `go/internal/billing/trial_test.go`: Ultra window and offer tests removed; fail-closed and non-trialing tests kept; Prague last-day test added.
- `go/internal/web/billing/ultra_trial.go`: deleted (POST `/predplatne/trial`).
- `go/internal/web/billing/table.go`, `routes_inventory_test.go`, `go/cmd/ubyhost-web/register_web_billing_test.go`: route lines removed (reverted to base).
- `go/internal/web/billing/plan_page.go`, `templates/billing_plan.tmpl`, `i18n.json`: CTA, `ShowUltraTrial`, `billing.ultra_trial.*` keys removed (reverted to base).

Standard trial and atomic write (F10 billing part):
- `go/internal/billingjob/trial.go` `startTrial`: runs in one transaction. The UPDATE and the `billing_status` audit row commit together, so a failed audit rolls back the trial. Adds guard `COALESCE(plan,'') IN ('','standard')`, so paid accounts are never trialled or mutated.
- `go/internal/billingjob/account.go`: `audit` takes an `auditExecer` (pool or tx). Other callers unchanged.

F18 fail-closed:
- `go/internal/web/team/handlers.go` (workspace switch handler, around line 494; the brief called it invite acceptance, but it is `TeamSwitchHandler`): reads `trial_ends_at` and checks through `workspaceHasPMS` (new, `go/internal/web/team/workspace_pms.go`), which calls `ResolveCapabilitiesAt`.
- `go/internal/web/properties/channels_link.go`: `hostHasPMS(host, now, getenv)` uses `ResolveCapabilitiesAt`. Callers updated: `apartment_detail.go:265`, `lists.go:282`.

Tests added:
- `go/internal/web/team/workspace_pms_test.go` (expired trial fails closed).
- `go/internal/web/properties/channels_link_test.go` (expired trial fails closed).
- `go/internal/billingjob/trial_pg_test.go` (standard pending starts trial and writes one audit row; max and ultra pending stay `trial_pending` with no audit row; PG, skipped here).

No change to `migrations_pg/`, `docs/privacy/RETENTION.md` (no new personal-data field), templates other than the reverted one, or CSS.

## Test commands and results

Run from `go/` unless noted. Results from the final tree at `dfd946b0c`.

1. `gofmt -l . 2>&1 | tail -30`: no output (clean).
2. `go vet ./internal/billing/... ./internal/billingjob/... ./internal/web/billing/... ./internal/web/team/... ./internal/web/properties/... 2>&1 | tail -30`: no diagnostics, exit 0. Module-download notices only.
3. `go test ./internal/billing/... -count=1 2>&1 | tail -30`: `ok  github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing`.
4. `go test ./internal/billingjob/... -count=1 2>&1 | tail -30`: `ok  .../internal/billingjob`.
5. `go test ./internal/web/billing/... -count=1 2>&1 | tail -30`: `ok  .../internal/web/billing`.
6. `go test ./internal/web/team/... ./internal/web/properties/... -count=1 2>&1 | tail -30`: `ok  .../internal/web/team`, `ok  .../internal/web/properties`.
7. `go test ./internal/schema/... -count=1 2>&1 | tail -30`: `ok  .../internal/schema`.
8. `python3 scripts/migration_guard.py origin/main 2>&1 | tail -30`: `migration guard: OK`.
9. `go test ./cmd/ubyhost-web/... -count=1 2>&1 | tail -30`: `ok  .../cmd/ubyhost-web`.

Pass and skip totals (`go test -v` over the five billing, billingjob, web/billing, team and properties packages, including subtests): 165 PASS, 113 SKIP. All SKIPs are PG-gated (`UBYHOST_TEST_DATABASE_URL is not set`), including `TestStartTrialIsStandardOnlyPG`. No FAIL.

## PostgreSQL

Not available. `/usr/lib/postgresql` is absent, no `psql` or `postgres` binary, `service postgresql` is unrecognized. apt has a candidate `postgresql 16`, not installed. I did not install it. Every DB behaviour above is unverified: the atomic startTrial transaction, the standard-only guard, and the `COALESCE(b.trial_ends_at,'')` team query.

## Residual risks and open questions

1. **Paid order placed while trial_pending now stalls.** `billing.Place` accepts orders in `trial_pending` (`go/internal/billing/order.go`, `Orderable`). After this change, a Max or Ultra order in that state is never trialled and nothing else activates it, so it stays `trial_pending`. Previously it got a 30-day paid trial. Needs an owner decision: activate paid orders immediately as the paused path does, or block paid ordering until a standard trial starts. `order.go` is outside this slice.
2. **Existing trialing Ultra rows.** Any `billing_account` row written by the removed trial (`plan='ultra'`, `status='trialing'`) still gets the F01 expiry flip in `finishTrial`. No backfill in this slice. Confirm no such rows exist in staging or prod. The PR is draft, so prod should have none.
3. **Team and properties tests cover the predicate, not the wiring.** `workspaceHasPMS` and `hostHasPMS` are unit-tested. The SQL and the handler call site are not, because the team package has no PG test helper.
4. **Ultra public page untouched.** `UltraPublicEnabled` (`go/internal/billing/capabilities.go:38`) still gates `/ultra` and the pricing link. Kept on purpose.
5. **Only one direct undated resolver call remains,** `ResolveCapabilities` inside `ResolveCapabilitiesAt` itself. Every other gate uses the dated resolver.
6. **Commit trailer.** The commit has a `Co-authored-by: jsfpechar-ops` line that I did not write. It came from the repo's commit setup. Remove it if unwanted.

## Next steps

- Owner answers risk 1 (paid order during trial_pending).
- Install PostgreSQL (`sudo apt-get install -y postgresql`), set `UBYHOST_TEST_DATABASE_URL`, rerun `go test ./internal/billingjob/... -run TestStartTrialIsStandardOnlyPG -v` and the full PG suite.
