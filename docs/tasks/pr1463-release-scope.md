# PR #1463 release scope

Internal note. Not linked from host navigation. Describes what this branch ships. Evidence is the file:line at HEAD `de74e3b20` (code removal commit), with the pre-removal anchor where the code was deleted.

## Shipped and runtime-wired (the release contract)

Verified in this slice with a non-test definition and a non-test caller or route:

- Leon per-topic autonomy policy: `go/internal/web/ai/leon_policy.go:38` (`ParseLeonTopicSetting`) is called by `go/internal/web/inbox/leon_policy_form.go:79`.
- Cleaner 3-tap card: `go/internal/web/cleaning/turnover.go:33` (`turnoverNext`) and `go/internal/web/cleaning/shared_turnover.go:78` (renders `cleaner_card.html`).
- 24 h receipt: `go/internal/web/hostweb/receipt_24h_pg.go:34` (`CountReceipt24h`), read by `go/internal/web/hostweb/ultra_today.go:57`.
- Shadow-mode graduation card: `go/internal/web/inbox/settings.go:27` and `:160-168`.
- Delegated-aware Ultra navigation: `go/internal/session/session.go:63,304` sets `Delegated`; `go/internal/hostweb/layout/layout.go:360,437` reads it.
- Journey stage kinds exist: `go/internal/pms/journey.go:19-22` (`access_ready`, `checkout_morning`, `post_stay_pulse`). The consent gate and the same-day reminder were not re-verified in this slice; confirm them in Slice 3 before this line is claimed as shipped.

Claimed by earlier slices but not confirmed at this HEAD in this slice. Do not describe them as shipped until the owning slice's report shows the runtime path:

- Leon Correct & teach (Slice 2): `go/internal/web/inbox/correct.go` exists; its route wiring was not traced here.
- PMS journey welcome and same-day reminder (Slice 3).
- Channex onboarding, reconnect with verifying state, overlap probe (Slice 4): no `overlap probe` or reconnect `verifying` symbol found in `go/internal/pms/channex`.
- Admin counters (Slice 5): no anchor found.

## Removed or never shipped

- Ultra free trial: removed in `dfd946b0c` (Slice 1). No `ultra_trial` reference in `go/`.
- Smart Pricing engine, UI, `00048_autopilot_pricing`, `EnqueueAutopriceARI`: removed in `9659a8c23`. Grep for `autoprice|EnqueueAutopriceARI|00048_autopilot_pricing` in `go/` and `migrations_pg/` is empty.
- Review Autopilot: removed in `de74e3b20`. Was `go/internal/web/reviews/autopilot.go:24` `EvaluateReviewAutopilot`, `:45` `AutopublishDelay`. No publish scheduler existed.
- Leon Ops intents: removed in `de74e3b20`. Was `go/internal/web/ai/leon_ops_intents.go:36` `EvaluateCheckInStatus`, `:56` `EvaluateEarlyCheckIn`, `:81` `EvaluateLateCheckout`, `:97` `EvaluateOrphanExtension`. No inbox dispatcher.
- SPD payment-QR upsell: removed in `de74e3b20`. Was `go/internal/web/ai/spd_upsell.go:22` `BuildUpsellSPDPayload`. No approved payment workflow.
- Risk Radar: removed in `de74e3b20`. Was `go/internal/pms/risk_radar.go:44` `EvaluateStayRisk`. No live signal source.
- Vacation Mode: removed in `de74e3b20`. Was `go/internal/team/vacation_mode.go:32` `ValidateVacationHandoff`, `:56` `IsVacationActive`.
- L3 autopilot evaluator: removed in `de74e3b20`. Was `go/internal/trustladder/l3_autopilot.go:69` `EvaluateL3Autopilot`. No unattended filing exists or was added. Unattended filing is a separate owner decision.
- UbyPort `FilingDestination`: removed in `de74e3b20`. Was `go/internal/ubyport/filing_target.go:13,36,42`. The live statutory filing path is `go/internal/actions/filing_target.go`, which is untouched.
- Off-app actions (`hostnotify`): removed in `de74e3b20`. Was `go/internal/hostnotify/handler.go:33` `RegisterRoutes` (never called from `go/cmd`), `token.go:57` `PeekToken`, `:61` `ConsumeToken`. Migration `00047_host_action_tokens.sql` removed with it. The never-registered retention step `go/internal/retention/steps.go:400` `stepHostActionTokens` and its PMS purge branch were removed too.
- Channex auto-import: removed in `de74e3b20`. Was `go/internal/pms/channex/discover.go:15` `PlanAutoImport`.
- iCal retirement: `DisableLegacyICalFeeds` removed in `de74e3b20` (was `go/internal/pms/ical_guard.go:52`). `FindLegacyICalOverlaps` stays; it is live via `go/internal/pms/pg_adapters.go:389`.
- Turnover alerts: `TurnoverAlert` and the `Alert*` constants removed in `de74e3b20` (were `go/internal/web/cleaning/turnover.go:176`).
- Quiet hours: `InQuietHours` and `parseClockMinutes` removed in `de74e3b20` (were `go/internal/web/ai/leon_policy.go:170,188`). The `QuietStart`/`QuietEnd` policy fields stay.
- `StaysOverlap`: removed in `de74e3b20` (was `go/internal/pms/ical_guard.go:40`). It had no production caller.

## Re-adding any of these

Each removed capability needs its own PR, a runtime caller in `go/cmd` or the web package, and the owner's acceptance before it ships.
