# 2147: Multi-Unit Space Categories, Pooled Availability & Derived Pricing Rules (Phase M2a)

Status: done
Depends on: 2146 | Base commit: f429a3bcf | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Upgrade `go/internal/pms/inventory.go` from single-unit `1 - activeCount` to pooled Space Category capacity across multiple physical Czech IDUB units (`pms_space_category` + explicit unit assignment with UbyPort filing protection), and add `go/internal/pms/pricing.go` supporting derived rate plans (Flexible / Non-Refundable) and weekend/seasonal/channel markup pricing rules.

## 2. Context

Migration `00039_pms_m2_multiunit_and_pricing.sql` is already applied.
Every inventory mutation MUST hold a deterministic advisory transaction lock (`LockSpaceCategoryTx` when apartment belongs to a category, or `LockApartmentInventoryTx` when standalone).
Czech legal filing guardrail: `AssignReservationUnit` MUST refuse to reassign a reservation whose guests already have `submit_state IN ('sent', 'accepted')` on UbyPort!

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/pms/inventory.go` | edit | Add pooled category capacity in `EnqueueEffectiveAvailabilityTx`, `ComputeEffectiveAvailabilityTx`, `LockSpaceCategoryTx`, and `AssignReservationUnit` (with overlap + UbyPort sent guard + audit). |
| `go/internal/pms/pricing.go` | create | Derived rate plan & pricing rule engine (`PricingRule`, `RatePlanRule`, `ComputeEffectivePriceMinor`, `PropagateDerivedRatePlansTx`, CRUD helpers for Space Categories, Derived Plans, and Pricing Rules). |
| `go/internal/pms/m2_multiunit_pricing_pg_test.go` | create | Real Postgres 17 integration tests proving pooled 3-unit capacity, manual block subtraction, explicit unit assignment + overlap/UbyPort-filed refusal, and derived rate plans + weekend/seasonal/channel pricing rule calculations & outbox propagation. |

## 4. Steps

1. Update `go/internal/pms/inventory.go` to support pooled `pms_space_category` capacity while keeping uncategorized single-unit apartments 100% backward compatible.
2. Create `go/internal/pms/pricing.go` with deterministic integer minor-unit math (half-to-even or rounded integer basis points, clamped >= 0), derived child plan propagation into `property_calendar_day` + `pms_ari_outbox`, and tenant-scoped Postgres CRUD for categories, rate plans, and pricing rules.
3. Write thorough real Postgres 17 tests in `go/internal/pms/m2_multiunit_pricing_pg_test.go` and run under `-race`.

## 5. Do not touch

- Existing `go/internal/pms/booking_ingest.go` ACK-after-commit invariant.

## 6. Commands

```bash
cd go && UBYHOST_TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" go test -race -count=1 ./internal/pms/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] Pooled 3-unit Space Category availability computes `3 - activeReservations - manualBlocks` (clamped >= 0) and pushes via `pms_ari_outbox`.
- [ ] `AssignReservationUnit` enforces tenant ownership, overlap protection, and refuses reassignment when any guest has `submit_state IN ('sent', 'accepted')`.
- [ ] Derived rate plans (e.g. Non-Refundable -10%) and weekend/seasonal/channel markup rules compute exact prices and propagate to `pms_ari_outbox`.
- [ ] All tests pass under `-race` against real Postgres 17.

## 8. Stop and ask

- Any existing `go/internal/pms` test breaks.

## 9. Report

Write `docs/tasks/2147-report.md` and set `Status: review`.
