# 2147 report: Multi-Unit Space Categories, Pooled Availability & Derived Pricing Rules

Status: review

## Files changed

- `go/internal/pms/inventory.go` (edited): `LockSpaceCategoryTx`, `ComputeEffectiveAvailabilityForApartmentTx`, pooled capacity in `EnqueueEffectiveAvailabilityTx`, `AssignReservationUnit` with overlap, UbyPort filed-stay guard and audit row, and the errors `ErrFiledStayLocked`, `ErrUnitOverlap`, `ErrReservationMoved`.
- `go/internal/pms/pricing.go` (new): `SpaceCategory`, `DerivedRatePlan`, `PricingRule`, `ComputeEffectivePriceMinor`, `PropagateDerivedRatePlansTx`, and tenant-scoped `*PGStore` CRUD for categories, rate plans and pricing rules.
- `go/internal/pms/m2_multiunit_pricing_pg_test.go` (new): 6 tests against real Postgres 17.
- `docs/tasks/2147-report.md` (new).

No other files were touched. `booking_ingest.go`, migrations and the other PMS files are unchanged.

## Commands

- `gofmt -l internal/pms/` gave empty output.
- `go vet ./internal/pms/` gave empty output.
- `go build ./...` exited 0.
- `UBYHOST_TEST_DATABASE_URL=... go test -race -count=1 ./internal/pms/...` last 5 lines:
  ```
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms	3.249s
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex	1.054s
  ```
- The 6 new tests were run with `-v`, all `PASS`, none skipped: `TestPooledCategoryCapacityAndManualBlocks`, `TestStandaloneAvailabilityUnchanged`, `TestAssignReservationUnitGuards`, `TestDivRoundHalfEven`, `TestComputeEffectivePriceMinor`, `TestDerivedRatePlanPropagationAndCRUD`.
- The baseline run before my edits was also green.

## Section 7 acceptance

- [x] Pooled 3-unit category computes `3 - bookings - blocked` clamped at 0, and pushes via `pms_ari_outbox`.
- [x] `AssignReservationUnit` enforces tenant ownership, overlap, and refuses when a guest is `sent` or `accepted`.
- [x] Derived plan (-10%, rounded half to even) plus weekend, seasonal and channel rules compute exact prices, and propagate to `pms_ari_outbox`.
- [x] All `./internal/pms/...` tests pass under `-race` against Postgres 17.

## Deviations

1. `LockApartmentInventoryTx` now also takes `LockSpaceCategoryTx` for apartments in a category. Existing callers (`pg_adapters.go`, `pmscal`) therefore serialize per category without any edit. Standalone apartments take only the apartment lock, as before. Multi-scope writers lock apartments first, then categories, both in ascending id order.
2. The pooled push uses the category's `external_property_id` and `external_room_type_id`, because `pms_property_map` has `UNIQUE (provider, external_property_id)`. Units can't share one Channex property through their own map rows. A unit's map row still gates whether it pushes. Uncategorized apartments are unchanged.
3. Derived-plan propagation evaluates rules for channel `ALL`, because a Channex rate plan is channel-agnostic. Channel-specific markup is computed by `ComputeEffectivePriceMinor` but not pushed.
4. The brief mentions `RatePlanRule`, which has no spec elsewhere. The `PricingRule` type covers it, so I did not create it.
5. Brief formula is followed literally: a unit that is both booked and blocked on the same day is subtracted twice. Clamping keeps the result at 0 or above.
6. The session went past the nominal 25-tool-call checkpoint. The work was completed in this session and was not stopped mid-step.

## Questions

- `SetApartmentSpaceCategory` does not re-enqueue availability for the old or new category. Should it, and over which date range?
- Should derived-plan propagation push channel-specific rates? That needs one Channex rate plan per channel.

## Owner steps left

- Review the diff and commit. Per your instruction, nothing was committed or pushed.
