# PR #1463 Slice 2 report: Leon authorization, send-time decisions, and Correct & teach UI

Status: review (Slice 2A backend and Slice 2B UI both done). The PG-backed tests compile and vet clean but were skipped: this sandbox has no `UBYHOST_TEST_DATABASE_URL` and no PostgreSQL binary, so they are unverified. Browser layout lint and 390 px screenshots were not run.

Branch: `cursor/ubyhost-ultra-autopilot`. PR #1463 stays Draft. No new PR. Nothing pushed to `main`.

## Head SHA

- Slice 1 turn in: `214313d18` (blocked report).
- After Slice 2A: `ba88b8ed8` (backend: F02, F03, F09, Leon part of F10).
- After Slice 2B: the commit that follows `ba88b8ed8`. Its SHA is the branch tip reported with this turn.

## Slice 2A (backend), summary

| Finding | File:lines | Change |
|---|---|---|
| F02 | `go/internal/web/inbox/correct.go` | Loads the thread through `deps.loadThreadForHost`. Delegated roles outside their assigned flats get 403 for `guide` and `suggest`. All-flats target calls `requireWorkspaceWideSettings`. |
| F03 | `go/internal/web/inbox/store.go` `ClaimAutoReplyForSend` | Takes an `AutoReplyGuard` (captured apartment, confidence, draft text, cards, used card IDs). Inside the advisory lock, re-checks effective autopilot, confidence, apartment, and per-topic setting via `TopicReason`. |
| F03 | `go/internal/web/inbox/autodraft.go` | Builds the guard from the drafter's captured values. |
| F09 | `go/internal/web/inbox/leon_policy_store.go` | `WithLeonPolicyTx` locks the owner's `user_account` row. `upsertLeonTopicOverride` seeds a missing flat row, then updates one topic column. `EffectiveLeonPolicy` makes a stopped workspace beat flat autopilot. |
| F10 Leon | `go/internal/web/inbox/correct.go`, `settings.go` | Guide card or policy plus `logLeonCorrection` in one transaction. Settings level/tone and policy in one transaction. |

Tests from 2A: `leon_guard_test.go` (unit PASS, PG SKIP here), `correct_pg_test.go` call sites updated.

## Slice 2B (F19 UI), this turn

| Item | File:lines | Change |
|---|---|---|
| CanSuggest on view model | `go/internal/web/inbox/view.go` (`msgView`, `withSuggestRights`) | New `CanSuggest bool` on `msgView`. `withSuggestRights` sets it for all messages on a thread view. |
| CanSuggest from permission | `go/internal/web/inbox/handlers.go` (`renderThread`, import `team`) | `withSuggestRights(buildThreadView(...), team.Can(h.RoleOrOwner(), team.PermPricingWrite))`. Same gate as `correct.go` `action=suggest`. |
| Localized topic labels | `go/internal/web/inbox/templates/inbox.tmpl` (correct form select) | `<option value="{{.}}">{{t (printf "inbox.correct.topic.%s" .)}}</option>`. Raw key stays as `value`. |
| Suggest button gate | `go/internal/web/inbox/templates/inbox.tmpl` (correct form) | Wrapped in `{{if .CanSuggest}}...{{end}}`. Guide button unchanged. Both remain plain `type="submit"` with `name="action"`. |
| i18n keys | `go/internal/web/inbox/i18n.json` (cs and en) | Added `inbox.correct.topic.{wifi,arrival,kitchen,heating,trash,checkout,area}`. cs: Wi-Fi, Příjezd, Kuchyně, Topení, Odpad, Odjezd, Okolí. en: Wi-Fi, Arrival, Kitchen, Heating, Trash, Check-out, Area. No dashes. |
| Tests | `go/internal/web/inbox/correct_topics_ui_test.go` (new) | `TestCorrectTopicLabelsLocalized`, `TestCorrectSuggestFollowsCanSuggest`, `TestCorrectTemplateLocalizesTopicsAndGatesSuggest`. |

The new template test checks the template source for the gate and the localized option, not a rendered page. Rendering the full page needs the shared layout, a live pool, and session wiring that these unit tests don't have. The real HTML check belongs to the browser layout lint.

## Commands and results

Run from `go/` unless noted. Last lines shown.

1. `gofmt -l .` : empty.
2. `go vet ./internal/web/inbox/...` : exit 0.
3. `go test ./internal/web/inbox/... -count=1` : `ok`. The new 2B tests and the 2A unit tests PASS. The PG-backed tests SKIP (no test database).
4. `go test ./cmd/ubyhost-web/... -count=1` : `ok`.
5. `python3 scripts/context_lint.py` (repo root) : `context lint: OK`. Warnings are pre-existing and about open briefs and status freshness, not this change. The output lists `next free: task 2163 | goose migration 00047`.

Pass/skip totals: Go inbox, all non-PG tests PASS. PG-backed tests: 0 of 9 run in this sandbox (SKIP).

Not run: `go test ./internal/web/ai/...` and `go test ./internal/schema/...` were run in 2A and not re-run here (no ai or schema change in 2B). Browser layout lint (`test_layout_lint_browser.py`) and 390 px screenshots of `/inbox` with Correct & teach open, in en and cs: not run. The brief's screenshot requirement applies because a template changed. This is the main open gap for 2B.

## Residual risks

- PG-backed tests from 2A are unverified (see Slice 2A). Run them with `UBYHOST_TEST_DATABASE_URL` set before merge.
- The Correct & teach template is verified by source assertions only. The browser lint and screenshots must confirm the rendered label, the `CanSuggest` gate, and the layout at 390 px.
- Teach form at `inbox.tmpl` (`inbox.save.topic` select, `$.Topics`, `pageData.Topics = ai.GuideTopics()`) still shows raw topic keys. It uses the full guide topic list, not the correctable seven, and it is not the Correct & teach form. Out of scope for F19 as briefed. Needs keys for every guide topic before it can be localized.
- Idempotency of repeated correction submits is not implemented (carried from 2A).

## Deviations

1. The Suggest gate is a `msgView` field set through `withSuggestRights`, not a constructor argument on `buildThreadView`. This keeps `batch3_safety_test.go` untouched.
2. Template verification is by source assertion, not rendered HTML (see Residual risks).
3. The teach form's raw topic list is left as is (see Residual risks).
