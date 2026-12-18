# 2168 report

Status: review | Branch: task/2168-go-headcount-audit-and-mail-alert | Executor: Haiku 5.5

## 1. git diff --stat

```
 docs/context/known-issues-recent.md            |  4 ++--
 go/internal/mail/outbox_drain.go               |  2 +-
 go/internal/mail/outbox_drain_test.go          | 27 +++++++++++++++++++++++++++
 go/internal/mail/outbox_markers.go             |  4 +++-
 go/internal/web/guest/party.go                 | 12 ++++++++++--
 go/internal/web/guest/party_lead_hooks_test.go | 21 ++++++++++++++++++++++
 6 files changed, 64 insertions(+), 6 deletions(-)
```
Plus `docs/tasks/2168-go-headcount-audit-and-mail-alert.md` (brief, committed first) and this report. No file outside §3 changed.

## 2. §6 commands (last output lines)

- `cd go && test -z "$(gofmt -l .)"` — no output (clean), exit 0
- `cd go && go vet ./internal/web/guest ./internal/mail 2>&1 | tail -30` — exit 0, no findings
- `cd go && go test ./internal/web/guest -run 'TestLeadLowered|TestAuditCritical1' -count=1 2>&1 | tail -30` — `ok .../go/internal/web/guest 0.068s`
- `cd go && go test ./internal/mail -count=1 2>&1 | tail -30` — `ok .../go/internal/mail 0.044s`
- `python3 scripts/context_lint.py 2>&1 | tail -30` — `context lint: OK`

## 3. §7 acceptance

- [x] Lowering writes `reservation_headcount_lowered` audit row, zero PII (`id=%d from=%d to=%d`), `owner_user_id` from the stay query (`s.ownerID`)
- [x] Restoring writes `reservation_headcount_restored`, same zero-PII detail format
- [x] Missing-stay outbox row (`{{guest_details}}`, no `guest_details_reservation_id`) fails on attempt 1 (`state='failed'`, `attempts=1`) and raises `mail_failed:<id>` — new `TestDrainMissingStayFailsOnFirstAttempt`
- [x] Transient mail errors still retry up to `obMaxAttempts = 8` (terminal condition only ORs `errors.Is(sendErr, errPermanentMailPayload)`)
- [x] All §6 commands exit 0

## 4. Deviations

- DB-backed tests SKIP in this sandbox: `UBYHOST_TEST_DATABASE_URL` is unset, so `TestLeadLoweredAndRestoredRunCompletionHooks`, `TestAuditCritical1…` and all mail `TestDrain*` tests (including the new one) skip; packages still report `ok`. New assertions compile (vet + build pass) but were not executed against a live DB here — CI must confirm them.
- Audit write implemented as the brief's helper option: inside `changeByLead`, right after `tx.Commit()`, via `d.pool.Exec`; non-fatal (`log.Printf` on error, matching `confirm_registration.go:76`). Added stdlib `fmt` import — no new dependency.
- `errPermanentMailPayload` wraps `ErrDecryption` too, so `errors.Is(err, ErrDecryption)` still holds (verified `TestDetailsMarkers` only asserts non-nil error).
- known-issues entries marked `**closed 2026-12-18**` in the file's existing style.

## 5. Questions

None.

## 6. Owner steps left

1. Review the PR; CI runs the DB tests with `UBYHOST_TEST_DATABASE_URL` set.
2. Merge via `scripts/merge-pr-on-green.sh`.
