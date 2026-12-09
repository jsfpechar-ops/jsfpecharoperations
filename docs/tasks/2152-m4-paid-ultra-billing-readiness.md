# 2152: Paid Ultra Self-Serve Billing Readiness (Phase M4.3)

Status: done
Depends on: 2146 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Add `"ultra"` to `go/internal/billing/engine.go` (`Plans`) alongside migration `00040`'s `billing_account_plan_check` update so self-serve Ultra plan ordering and upgrades work end-to-end in Postgres once the owner confirms final CZK bands and sets `UBYHOST_ULTRA_PUBLIC=1`, while keeping all existing `standard`/`max` golden tests 100% green and `UBYHOST_ULTRA_PUBLIC=0` dark by default.

## 2. Context

`go/internal/billing/quote.go` already supports `"ultra"` (indicative bands 300/260/230 CZK/mo).
`migrations_pg/00040_pms_m4_team_rbac_and_ultra_billing.sql` already widens `billing_account_plan_check` to `('standard', 'max', 'ultra')`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/billing/engine.go` | edit | Add `"ultra"` to `Plans` and ensure plan-change / ordering / quote paths handle `"ultra"` cleanly without altering `standard`/`max` golden behavior. |
| `go/internal/billing/ultra_billing_pg_test.go` | create | Real Postgres 17 integration test proving `"ultra"` plan creation, upgrade from `max` -> `ultra`, and `ResolveCapabilities` activation when `UBYHOST_PMS_ENABLED=1` (and dark when `0`). |

## 4. Steps

1. Inspect `go/internal/billing/engine.go` and `go/internal/billing/engine_test.go` to confirm no golden test breaks when `"ultra"` is added to `Plans`.
2. Update `go/internal/billing/engine.go` cleanly.
3. Write `go/internal/billing/ultra_billing_pg_test.go` and run `go test -race -count=1 ./internal/billing/...` against real Postgres 17.

## 5. Do not touch

- Do NOT modify `testdata/engine_golden.json` or `testdata/quote_fixtures.json`, and do NOT flip `UBYHOST_ULTRA_PUBLIC` to `1`.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/billing/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] All existing `go/internal/billing` golden tests pass with zero diff.
- [ ] Real Postgres 17 test proves `"ultra"` plan creation, `max -> ultra` upgrade, and capability gating.

## 8. Stop and ask

- Any existing billing golden test fails due to adding `"ultra"`.

## 9. Report

Write `docs/tasks/2152-report.md` and set `Status: review`.
