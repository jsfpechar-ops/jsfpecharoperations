# 2107: Booking-confirmation email intake parser (`go/internal/intake`)

Status: review
Depends on: none | Base commit: 41fd6dd34 | Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9
Executor: Haiku 5.5 | Fits one session: 20 tool calls, 40k tokens

## 1. Objective

Create pure-Go package `go/internal/intake` that deterministically parses pasted or forwarded Airbnb, Booking.com, and direct Czech/English booking confirmation emails into structured stay-creation fields (`CheckIn`, `CheckOut`, `Nights`, `GuestCount`, `Channel`, `ConfirmationCode`, `PropertyHint`, `Confidence`, `MissingFields`), with zero LLM guesswork and zero passport/card PII retention.

## 2. Context

Hard rules: privacy first (#2 — never extract or retain passport numbers, credit card numbers, or raw email bodies), no new dependencies (#4 — stdlib `regexp`/`strings`/`time` only), Go first (#11), never push to `main` (#8).

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/intake/booking_email.go` | create | `ParsedBooking`, `ParseBookingEmail(rawText string, now time.Time) ParsedBooking` |
| `go/internal/intake/booking_email_test.go` | create | Unit tests covering Airbnb EN, Booking.com CS/EN, ISO/dotted/month dates, guest counts, confirmation codes, missing fields, and confidence levels |

No other file may change.

## 4. Steps

1. **Create `go/internal/intake/booking_email.go`.**
   - Define `ParsedBooking` (all snake_case JSON tags):
     `Channel string` (`"airbnb" | "booking" | "direct"`), `ConfirmationCode string`, `CheckIn string` (`YYYY-MM-DD`), `CheckOut string` (`YYYY-MM-DD`), `Nights int`, `GuestCount int`, `PropertyHint string`, `Confidence string` (`"high" | "medium" | "low"`), `MissingFields []string`.
   - `ParseBookingEmail(rawText string, now time.Time) ParsedBooking`:
     - Detect `Channel`: lowercase contains `"airbnb"` -> `"airbnb"`; contains `"booking.com"` or `"rezervace číslo"` or `"pin code"` -> `"booking"`; else `"direct"`.
     - Extract `ConfirmationCode`:
       - Airbnb 10-char uppercase alphanumeric code starting with `HM` (`\bHM[A-Z0-9]{8}\b`).
       - Booking.com numeric reservation code (`(?i)(?:confirmation|reservation|rezervace|číslo)[^0-9]{0,20}(\d{8,12})`).
     - Extract dates: scan `rawText` in order for valid calendar dates across 3 formats:
       1. ISO `YYYY-MM-DD`
       2. Czech dotted `D.M.YYYY` or `DD.MM.YYYY` (with optional space after dot: `10. 12. 2026`)
       3. English month name `Jan 10, 2026` / `10 Jan 2026` / `December 10, 2026` / `10 December 2026` (all 12 English short & full month names, case-insensitive)
       - Deduplicate consecutive identical dates; pick first date as `CheckIn` and first subsequent date strictly after `CheckIn` as `CheckOut` (if `CheckOut.After(CheckIn)`, set `Nights = int(CheckOut.Sub(CheckIn).Hours()/24)`).
     - Extract `GuestCount`: match `(?i)\b([1-9][0-9]?)\s*(?:guests?|adults?|host[ůyé]?|osob[ya]?)\b` (clamped to `1..60`).
     - Extract `PropertyHint`: match first line starting with `(?i)(?:listing|property|apartment|ubytování|apartmán)\s*:\s*(.+)` (trimmed, clipped to 80 runes).
     - Compute `MissingFields`: append `"check_in"` if empty, `"check_out"` if empty, `"guest_count"` if `0`.
     - Compute `Confidence`: `"high"` if `CheckIn != "" && CheckOut != "" && Nights > 0 && GuestCount > 0`; `"medium"` if `CheckIn != "" && CheckOut != "" && Nights > 0`; else `"low"`.
2. **Create `go/internal/intake/booking_email_test.go`.**
   - Test at least 5 realistic cases:
     1. Airbnb EN email (`HM1234ABCD`, `Dec 10, 2026` -> `Dec 13, 2026`, `2 guests`, `Property: Vinohrady 3`) -> `high` confidence, `Nights == 3`.
     2. Booking.com Czech email (`Booking.com`, `Rezervace číslo 4928173645`, `15. 12. 2026` -> `18. 12. 2026`, `3 hosté`, `Ubytování: Karlín Loft`) -> `high` confidence, `Nights == 3`.
     3. Direct ISO email (`2026-12-20` to `2026-12-22`, no guest count) -> `medium` confidence, `MissingFields` contains `"guest_count"`.
     4. Unparseable / empty text -> `low` confidence, `MissingFields` has `check_in`, `check_out`, `guest_count`.
     5. Same-day / reversed dates -> `CheckOut` ignored so `Nights == 0`.
   - Run §6 commands and commit: `2107 step 1`.

## 5. Do not touch

- No Python edits, no migrations, no external dependencies, no existing Go files.

## 6. Commands

```bash
cd go && gofmt -l internal/intake/ && go vet ./internal/intake/... && go test -count=1 ./internal/intake/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -15
```

## 7. Acceptance criteria

- [ ] `go/internal/intake/booking_email.go` parses Airbnb, Booking.com, and direct Czech/English emails deterministically with stdlib only.
- [ ] All 5 test cases pass.
- [ ] All §6 commands pass with 0 errors.

## 8. Stop and ask

- Any test fails twice after one fix attempt.
- Reached 20 tool calls or ~40k tokens.

## 9. Report

Write `docs/tasks/2107-report.md` (<= 400 tokens), set `Status: review`, and commit (`2107 report`).
