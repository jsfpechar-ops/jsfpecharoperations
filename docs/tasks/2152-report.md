# 2152 report: Paid Ultra self-serve billing readiness (M4.3)

Status: blocked
Executor: Haiku 5.5 | Brief: docs/tasks/2152-m4-paid-ultra-billing-readiness.md

## Files changed

| Path | Change |
|---|---|
| `go/internal/billing/ultra_billing_pg_test.go` | new: 3 tests (ultra plan create, max to ultra upgrade, capability gating) |
| `go/internal/billing/engine.go` | not changed (see Deviations) |
| `go/internal/billing/testdata/*` | not changed |

`UBYHOST_ULTRA_PUBLIC` is untouched and still defaults to `0` (`docs/ENVIRONMENT.md`).

## Commands

Baseline before any change, then after the new test file:

```
UBYHOST_TEST_DATABASE_URL=$UBYHOST_TEST_DATABASE_URL go test -race -count=1 ./internal/billing/...
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing	6.334s
```

New ultra tests (`-run Ultra -v`), last lines:

```
--- PASS: TestUltraBillingAccountCreatesUnderPlanCheck (0.26s)
--- PASS: TestUltraUpgradeFromMaxViaApplyChange (0.23s)
--- PASS: TestUltraCapabilitiesFailClosedWithoutPMS (0.00s)
    --- PASS: TestUltraCapabilitiesFailClosedWithoutPMS/active_with_PMS_on (0.00s)
    --- PASS: TestUltraCapabilitiesFailClosedWithoutPMS/active_with_PMS_off (0.00s)
    --- PASS: TestUltraCapabilitiesFailClosedWithoutPMS/paused_with_PMS_on (0.00s)
PASS
ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing	1.520s
```

Negative check, `Plans` with `"ultra"` added, `-run TestEngineTablesMatchPython`:

```
--- FAIL: TestEngineTablesMatchPython (0.00s)
    engine_test.go:212: plans or intervals differ
```

The edit was reverted right after; `git status` shows no change to `engine.go`.

`gofmt -w` run on the new file; `gofmt -l internal/billing/` is clean.

## Section 7 acceptance

- [x] All existing `go/internal/billing` golden tests pass with zero diff (golden files untouched).
- [ ] Ultra plan ordering through the order path (`Plans`) is NOT done; blocked, see below.
- [x] Real Postgres 17 test proves `"ultra"` account creation under `billing_account_plan_check` (migrations `00001` to `00041`).
- [x] Real Postgres test proves `max -> ultra` upgrade via `ApplyChange` (229 to 300 CZK for 1 apartment, applied `now`).
- [x] `ResolveCapabilities("ultra", ...)` gates correctly: full with `UBYHOST_PMS_ENABLED=1` and `active`; closed with `0` or `paused`.

## Deviations

Done: steps 1 and 3 (inspect, write and run the PG test). Step 2 (`Plans` edit) is not done: it breaks the golden parity test, which is brief section 8 stop condition.

Blocked item: adding `"ultra"` to `Plans` in `go/internal/billing/engine.go` makes `TestEngineTablesMatchPython` fail, because `testdata/engine_golden.json` (generated from the Python `PLANS` table) pins `plans` to `["standard","max"]`. Brief section 5 forbids editing the golden file.

Also, `go/internal/billing/order.go:116` validates the plan against `Plans`, so the order path still rejects `"ultra"`. The `ApplyChange` upgrade path does not, so the test is valid without the change.

Not committed, not pushed, no PR opened, as the owner instructed.

## Questions

1. Should `"ultra"` be added to `PLANS` in the Python oracle (`App/app/billing.py`) and the golden regenerated with `App/scripts/billing_fixtures.py`? That is the only path that keeps Go and Python in parity while `Plans` includes `"ultra"`. Alternative: a separate Go-only orderable list in `order.go`, which would diverge from the Python oracle. Recommendation: the first option.

## Owner steps left

1. Decide question 1 above.
2. After the decision, the brief can be re-run to add `"ultra"` to `Plans` and check the order path.
3. Keep `UBYHOST_ULTRA_PUBLIC=0` until the final CZK bands are confirmed.
