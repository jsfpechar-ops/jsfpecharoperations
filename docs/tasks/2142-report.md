# 2131 report

Status: review

## Review fixes applied (orchestrator review of 2131)

- `types.go`: `RoomStay.Days` is `map[string]string` (live `staging.channex.io` shape). `BookingRevision.BookingID` added. `WebhookEvent` gained `UserID`, `BookingID`, `MessageThreadID`. `Provider` gained `CreateOneTimeToken(ctx, propertyID, groupID, username)`.
- `channex/webhook.go`: parses top-level `user_id`, and payload `booking_id` / `message_thread_id`. `ObjectID` takes the first non-empty of `revision_id`, `id`, `booking_id`, `message_thread_id`.
- `channex/testdata/booking_revision.json`: `booking_id` is `bk-syn-001`, and `rooms[].days` is a map (room 0: `2026-12-09` and `2026-12-10` at `95.00`).
- `channex/provision.go`, `messaging.go`: one-time token route is `POST /api/v1/auth/one_time_token` (`property_id`, optional `group_id`, `username` -> `data.token`). iFrame URL is `/auth/exchange`, with the token in `oauth_session_key`. Review reply body is `{"reply":{"reply":...}}`.
- `channex/client.go`: trimmed to 276 lines (`min` in `backoff`, single-statement decode in `do`). Behavior unchanged.
- Test suite split. `client_test.go` (test server, auth, retry, error redaction, provision, rate plan, token, iFrame URL, install, Provider check), `ari_bookings_test.go` (ARI, restrictions, compression, bookings, masked detection), `messaging_webhook_test.go` (threads, messages, reviews, signatures, webhook parsing). Old 588-line `client_test.go` and `sig_helpers_test.go` removed.

## Verification

- `cd go && GOTOOLCHAIN=auto go test -race -count=1 ./internal/pms/...`: `ok .../pms/channex` (35 top-level tests, table cases included, 0 fail).
- `cd go && GOTOOLCHAIN=auto go vet ./internal/pms/...`: clean.
- `gofmt -l go/internal/pms`: empty.
- Line counts: every file under `go/internal/pms/` is under 280 lines. Largest: `client.go` 276, `types.go` 188, `client_test.go` 238, `ari_bookings_test.go` 141, `messaging_webhook_test.go` 106.

## Files changed (all under go/internal/pms/ and docs/tasks/)

- `types.go`, `compress.go` (unchanged), `channex/client.go`, `provision.go`, `ari.go` (unchanged), `bookings.go` (unchanged), `messaging.go`, `webhook.go`.
- `channex/testdata/`: `booking_revision.json`, `message_thread.json`, `review_webhook.json`. All synthetic, example.com mails.
- `channex/client_test.go`, `channex/ari_bookings_test.go`, `channex/messaging_webhook_test.go`.
- Removed: `channex/sig_helpers_test.go`, and the old `channex/client_test.go` (replaced).

## Deviations and open items

- Fixtures are synthetic. The `days` map and `booking_id` follow the brief's live staging shape. They were not re-probed against staging in this run.
- The one-time token request body is wrapped as `{"one_time_token":{...}}`. The wrapper is unverified against live docs.
- Booking message route (`POST /api/v1/bookings/{id}/messages`) and GET response shapes for threads and messages remain unverified against staging.
- `ObjectID` fallback order (`revision_id`, `id`, `booking_id`, `message_thread_id`) is a choice made here, not a Channex contract. Confirm against live payloads.
- `Retry-After` is capped at 60 s; the HTTP-date form is ignored. `MaxRetries` < 0 disables retries, 0 means default 3.
- Not pushed, per the brief.

## Questions

- Confirm the one-time token body wrapper and the iFrame `oauth_session_key` parameter end-to-end on staging before enabling the token path.

## Owner steps left

- Push the branch when ready: `git push -u origin cursor/pms-whitelabel-nextpax-plan-074c`.
