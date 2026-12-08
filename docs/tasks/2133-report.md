# 2133 report

Status: review

## Files changed

- `go/internal/pms/channex/webhook.go`: `VerifyChannexHMAC(secret, timestamp, sig, body, now)`. Signs `timestamp + "." + body`, lowercase hex, checks each comma-separated signature with `hmac.Equal`, 300 s replay window. Old `VerifyWebhookSignature` removed.
- `go/internal/pms/channex/webhook_hmac_test.go` (new): single sig, rotation, replay window, tampered body or timestamp, empty secret, non-numeric timestamp.
- `go/internal/pms/channex/messaging_webhook_test.go`: old signature test removed.
- `go/internal/pms/webhook_handler.go`: headers `x-hmac-signature-256` and `x-hmac-timestamp`, injectable `Now`.
- `go/internal/pms/webhook_handler_test.go`: updated to the new verifier shape.
- `go/internal/pms/types.go`, `booking_ingest.go`, `channex/bookings.go`: `ListBookingsSince` added to `Provider`, `BookingProvider` and `channex.Client`.
- `go/internal/pms/booking_ingest.go`: masked contact is saved and acked with `pms_contact_masked`. Foreign guests set `ForeignGuest` with no exception. `RecoverBookingsSince` persists without ACK.
- `go/internal/pms/booking_webhook_test.go`: updated, plus a recovery test.
- `go/internal/pms/pg_adapters.go` (new, 243 lines): `ARIQueue`, `ExceptionSink`, `PropertyResolver` and `BookingWriter` on `*PGStore`.
- `go/cmd/ubyhost-web/register_pms.go` (new) and `register_pms_test.go` (new): `/webhooks/channex` and `pms_worker`.

## Commands (last lines)

- `GOTOOLCHAIN=auto go test -race -count=1 ./internal/pms/... ./cmd/ubyhost-web/...`:
  `ok  .../internal/pms 1.054s`, `ok  .../internal/pms/channex 1.040s`, `ok  .../cmd/ubyhost-web 3.987s`
- `GOTOOLCHAIN=auto go vet ./internal/pms/... ./cmd/ubyhost-web/...`: no output, exit 0
- `gofmt -l internal/pms cmd/ubyhost-web/register_pms*.go`: no output
- `python3 scripts/context_lint.py`: `next free: task 2142 | goose migration 00034`, `context lint: OK` (WARN lines are pre-existing)

## Section 7

- [x] Ack never runs after a failed write, and runs after commit (`TestUpsertFailureNeverAcks`, `TestAckOnlyAfterPersist`).
- [x] Filed-stay change raises critical `pms_filed_stay_changed`. The adapter skips the reservation update on `FiledConflict`.
- [x] `POST /webhooks/channex`: 401 on bad HMAC, own echo ignored, 404 when off (`register_pms_test.go`, `webhook_handler_test.go`).
- [x] `go test -race` and `go vet` clean.
- [ ] Hourly drift reconciliation, `pushing` reaper and cross-tick FIFO guard: not in this step.

## Deviations

- The brief's `ARIQueueStore` is the code's `ARIQueue`. Implemented on `PGStore`.
- Masked values (`***`) are never written. Mail and country are stored empty, and the update keeps existing values.
- `pms_foreign_guest` exception removed. `BookingInput.Foreign` renamed to `ForeignGuest`. A masked country is not flagged as foreign.
- Recovery never ACKs. Feed poller still owns ACK.
- Webhook nudges the worker through a buffered channel, not a queue table, because no queue table exists.
- Poll interval is 15 min (per the request). The brief said 10 min.
- New env vars: `CHANNEX_WEBHOOK_SECRET`, `CHANNEX_USER_ID`, `CHANNEX_API_KEY`, `CHANNEX_BASE_URL` (default `https://staging.channex.io`). Not yet in `docs/ENVIRONMENT.md`.
- `summary_cs` equals the English detail. Czech copy is not written.
- `reservation.status` is `active` or `cancelled`, and `source` is `channex`. Both are assumed from column defaults.
- `/api/v1/bookings` response shape is unverified. `id` is used as `BookingID` when `booking_id` is missing.
- `go/internal/pms/store.go` is 297 lines. It predates this step and was not touched.

## Questions

1. Confirm `reservation.status` values and whether `/api/v1/bookings` returns `booking_id`.
2. Production Channex base URL, to replace the staging default.

## Owner steps left

- Add the four `CHANNEX_*` secrets in Cloud Agents > Secrets when the PMS flag is turned on.
- Add the new env vars to `docs/ENVIRONMENT.md`.
- Not pushed. Branch `cursor/pms-whitelabel-nextpax-plan-074c` is committed locally only.
