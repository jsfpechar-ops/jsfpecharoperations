# 2106: Proactive Morning Brief package (`go/internal/briefing`)

Status: review
Depends on: 2105 | Base commit: 41fd6dd34 | Branch: cursor/phase2-leon-loop-and-trust-ladder-6ff9
Executor: Haiku 5.5 | Fits one session: 20 tool calls, 40k tokens

## 1. Objective

Create pure-Go package `go/internal/briefing` that produces a single, zero-PII daily operational briefing for a host workspace by combining upcoming 48h arrivals, open canonical exceptions, 30-day zero-touch telemetry, and property Trust Ladder status.

## 2. Context

Hard rules: UbyPort filing correctness (#1), privacy first (#2 — zero guest names, emails, or passport numbers), no new dependencies (#4), Go first (#11), never push to `main` (#8).

Verified Postgres schema (`reservation`, `apartment`, `guest`):
- `reservation`: `(id, apartment_id, date_from, date_to, status, archived_at, registration_completed_at, declared_guests, expected_guests_override)`
- `apartment`: `(id, owner_user_id, internal_name, archived_at)`
- `guest`: `(id, reservation_id, nationality, submit_state, archived_at)`

Verified Go packages (no need to open):
- `exceptions.ListUnified(ctx, pool, ownerID, limit int) ([]exceptions.Exception, error)` (`Exception` has `Severity string` — `exceptions.SeverityCritical` == `"critical"`)
- `telemetry.LiveZeroTouchSummary(ctx, pool, ownerID, windowDays int, now time.Time) (telemetry.ZeroTouchSummary, error)` (`ZeroTouchSummary` has `ZeroTouchRatePct float64`, `TotalStays int`, `RejectedFilings int`)
- `trustladder.PortfolioStatus(ctx, pool, ownerID, windowDays int, now time.Time) (trustladder.PortfolioLadderReport, error)` (`PortfolioLadderReport` has `Properties []trustladder.PropertyLadderStatus`, where each has `CanGraduate bool`)

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/briefing/briefing.go` | create | `ArrivalItem`, `DailyBriefing`, `FormatHeadlines` (pure), `BuildDailyBriefing` (owner-scoped Postgres) |
| `go/internal/briefing/briefing_test.go` | create | Unit tests for `FormatHeadlines` (calm day, critical exceptions, arrivals + graduation) and `BuildDailyBriefing` nil/invalid input guards |

No other file may change.

## 4. Steps

1. **Create `go/internal/briefing/briefing.go`.**
   - Define `ArrivalItem` (all snake_case JSON tags):
     `ReservationID int64`, `ApartmentID int64`, `PropertyName string`, `DateFrom string`, `DateTo string`, `ExpectedGuests int`, `RegisteredGuests int`, `RegistrationComplete bool`, `ForeignGuests int`, `ForeignSent int`, `URL string`.
   - Define `DailyBriefing` (all snake_case JSON tags):
     `GeneratedAtUTC string`, `TodayPrague string`, `HeadlineEN string`, `HeadlineCS string`, `ArrivalsNext48h []ArrivalItem`, `CriticalCount int`, `OpenExceptionCount int`, `Exceptions []exceptions.Exception`, `ZeroTouchRatePct float64`, `TotalStays30d int`, `GraduatableProperties int`.
   - Define pure `FormatHeadlines(arrivals, critical, openExceptions, graduatable int) (en, cs string)`:
     - When `critical > 0`:
       - EN: `fmt.Sprintf("%d critical issue(s) need attention (%d open total), %d arrival(s) in the next 48h.", critical, openExceptions, arrivals)`
       - CS: `fmt.Sprintf("%d kritický problém vyžaduje pozornost (celkem %d otevřených), %d příjezdů v příštích 48 h.", critical, openExceptions, arrivals)`
     - Else when `openExceptions > 0`:
       - EN: `fmt.Sprintf("No critical issues. %d item(s) to review and %d arrival(s) in the next 48h.", openExceptions, arrivals)`
       - CS: `fmt.Sprintf("Žádné kritické problémy. %d položek ke kontrole a %d příjezdů v příštích 48 h.", openExceptions, arrivals)`
     - Else if `graduatable > 0`:
       - EN: `fmt.Sprintf("All clear — %d arrival(s) in the next 48h and %d property(ies) ready for Autopilot.", arrivals, graduatable)`
       - CS: `fmt.Sprintf("Vše v pořádku — %d příjezdů v příštích 48 h a %d ubytování připraveno na Autopilot.", arrivals, graduatable)`
     - Else:
       - EN: `fmt.Sprintf("All clear — %d arrival(s) in the next 48h and 0 open exceptions.", arrivals)`
       - CS: `fmt.Sprintf("Vše v pořádku — %d příjezdů v příštích 48 h a 0 otevřených upozornění.", arrivals)`
   - Define `BuildDailyBriefing(ctx context.Context, pool *pgxpool.Pool, ownerID int64, now time.Time) (DailyBriefing, error)`:
     - Validate `pool != nil` and `ownerID > 0`. Default `now` to `time.Now().UTC()` if zero.
     - Compute `today := deadlines.LocalNow(now).Format("2006-01-02")` and `cutoff := deadlines.LocalNow(now).AddDate(0, 0, 2).Format("2006-01-02")`.
     - Query upcoming 48h arrivals (strictly owner-scoped, zero guest PII):
       ```sql
       SELECT r.id, r.apartment_id, a.internal_name,
              substr(r.date_from, 1, 10), substr(r.date_to, 1, 10),
              COALESCE(r.expected_guests_override, r.declared_guests, 0),
              COALESCE(r.registration_completed_at, '') <> '',
              (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL),
              (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND UPPER(COALESCE(g.nationality,'')) NOT IN ('', 'CZE')),
              (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.archived_at IS NULL AND UPPER(COALESCE(g.nationality,'')) NOT IN ('', 'CZE') AND g.submit_state = 'sent')
       FROM reservation r
       JOIN apartment a ON a.id = r.apartment_id
       WHERE a.owner_user_id = $1
         AND r.status = 'active' AND r.archived_at IS NULL
         AND COALESCE(r.source, '') <> 'demo'
         AND substr(r.date_from, 1, 10) >= $2
         AND substr(r.date_from, 1, 10) <= $3
       ORDER BY substr(r.date_from, 1, 10) ASC, r.id ASC
       LIMIT 30
       ```
     - Call `exceptions.ListUnified(ctx, pool, ownerID, 20)`. Count `CriticalCount` where `ex.Severity == exceptions.SeverityCritical`.
     - Call `telemetry.LiveZeroTouchSummary(ctx, pool, ownerID, 30, now)`.
     - Call `trustladder.PortfolioStatus(ctx, pool, ownerID, 30, now)`. Count `GraduatableProperties` where `p.CanGraduate`.
     - Call `FormatHeadlines` and return `DailyBriefing`.
2. **Create `go/internal/briefing/briefing_test.go`.**
   - Test all 4 branches of `FormatHeadlines` (critical, non-critical open, all-clear with graduatable, all-clear calm) and `BuildDailyBriefing` nil pool / invalid ownerID errors.
   - Run §6 commands and commit: `2106 step 1`.

## 5. Do not touch

- No Python edits, no migrations, no existing Go files.

## 6. Commands

```bash
cd go && gofmt -l internal/briefing/ && go vet ./internal/briefing/... && go test -count=1 ./internal/briefing/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -15
```

## 7. Acceptance criteria

- [ ] `go/internal/briefing/briefing.go` compiles cleanly and returns zero guest PII.
- [ ] `FormatHeadlines` and input guards are covered by unit tests.
- [ ] All §6 commands pass with 0 errors.

## 8. Stop and ask

- Any test fails twice after one fix attempt.
- Reached 20 tool calls or ~40k tokens.

## 9. Report

Write `docs/tasks/2106-report.md` (<= 400 tokens), set `Status: review`, and commit (`2106 report`).
