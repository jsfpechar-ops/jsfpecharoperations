# 2107 report: Booking-confirmation email intake parser

Status: review
Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9 (not pushed)

## Files changed

- `go/internal/intake/booking_email.go` (new): `ParsedBooking`, `ParseBookingEmail`. Stdlib only (`regexp`, `sort`, `strconv`, `strings`, `time`, `unicode/utf8`).
- `go/internal/intake/booking_email_test.go` (new): 6 table cases (the 5 from the brief, plus a same-day case).
- `docs/tasks/2107-booking-email-intake.md`: Status set to `review`.

## Section 6 results

- `gofmt -l internal/intake/`: no output (clean).
- `go vet ./internal/intake/...`: no output (clean).
- `go test -count=1 ./internal/intake/...`: `ok ... internal/intake 0.002s`.
- `python3 scripts/context_lint.py`: `context lint: OK` (pre-existing WARN lines about other briefs and App/ status drift, unrelated to this change).

## Section 7

- [x] Parser is stdlib only and deterministic.
- [x] All 5 test cases pass.
- [x] All §6 commands pass with 0 errors.

## Deviations

- Guest regex: the brief's `host[ůyé]?` pattern is written as explicit alternatives (`hosté|hosty|hostů|host`) followed by `(?:[^\p{L}]|$)` instead of a trailing `\b`. Go's `\b` is ASCII-only, so it would not match `3 hosté` before a space. Same intent, all listed forms still match.
- The `now` parameter is accepted but unused, as the brief's signature requires.

## Commits

- `2107 step 1` (02be2ae51)
- `2107 report` (this commit)

## Questions

- None.

## Owner steps left

- Review and open a PR from `cursor/phase2-leon-loop-and-trust-ladder-6ff9` when ready (not pushed by the executor, per instructions).
