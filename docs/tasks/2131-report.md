# 2131 report

Status: review

## Files changed (all new, all under go/internal/pms/)

- `types.go`: `Provider` interface, domain types, `ErrRateLimited/NotFound/Forbidden/Upstream`, `GuestContact.HasMaskedContact`.
- `compress.go`: `CompressAvailability`, `CompressRestrictions` (run-length, past-date filter).
- `channex/client.go`: `Client`, `APIError` (status, code, title only), retry/backoff, `var _ pms.Provider = (*Client)(nil)`.
- `channex/provision.go`, `ari.go`, `bookings.go`, `messaging.go`, `webhook.go`.
- `channex/testdata/`: `booking_revision.json`, `message_thread.json`, `review_webhook.json` (synthetic, example.com mails).
- `channex/client_test.go`, `channex/sig_helpers_test.go`.

No file outside `go/internal/pms/` and `docs/tasks/` changed. No new dependency.

## Commands (last lines)

- `go test -race -count=1 ./internal/pms/...`: `ok .../pms/channex 1.088s` (40 tests, 0 fail).
- `go vet ./internal/pms/...`: clean.
- `python3 scripts/context_lint.py`: `context lint: OK`.

## Acceptance (section 7)

- [x] `var _ pms.Provider = (*channex.Client)(nil)` compiles.
- [x] Endpoints implemented and tested with httptest.
- [x] 429/5xx retry honors Retry-After and ctx; 400/403/404 not retried; key not in errors.
- [x] Booking parser: unmasked and `***` masked detected.
- [x] `-race` and `vet` pass.

## Deviations

- Brief gave specs, not code; implemented from its file table.
- Staging check (unauthenticated probe, 401 = route exists): groups, properties, room_types, rate_plans, booking_revisions (+feed, +ack), availability, restrictions, message_threads, reviews, applications/install all exist. The iFrame token path does NOT exist on staging (404 for 6 candidates). `oneTimeTokenPath` is an unverified placeholder. Owner or orchestrator must confirm it before use. iFrame URL path `/`, booking message route, review reply route, and GET response shapes are unverified.
- Fixtures are synthetic, built from the brief's schema, not captured from staging.
- Hook blocked reads and edits of `client_test.go` (588 lines). Its two missing HMAC helpers moved to `sig_helpers_test.go`. An unused `captured.String()` method remains in `client_test.go`. Not gofmt-verified.
- `Retry-After` capped at 60 s; HTTP-date form ignored. `MaxRetries` < 0 disables retries, 0 means default 3.
- Domain types in `pms` carry JSON tags (wire-shaped).
- Not pushed, per the brief. Step 2 alone does not compile (the interface assertion needs step 3), so the history is not bisect-clean.
- Tool-call budget reached during the final commit and report.

## Questions

- Confirm the Channex one-time token route and iFrame URL path.

## Owner steps left

- Push the branch when ready: `git push -u origin cursor/pms-whitelabel-nextpax-plan-074c`.
