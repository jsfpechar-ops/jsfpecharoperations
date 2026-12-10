# PR #1463 Slice 2 report: Leon authorization and send-time decisions (F02, F03, F09, Leon-part of F10, F19)

Status: blocked

Brief: `/cursor/stores/bc-5a7f9311-8df4-4aaa-9362-5342577d0da1/internal/pr1463-remediation/slice-2-leon.md`
Branch: `cursor/ubyhost-ultra-autopilot`. PR #1463 stays Draft. No new PR. No push to `main`.

## Head SHA

- In: `5677d9422` (branch tip, matches the expected starting HEAD).
- Brief "target head going in" `9659a8c2302495481abed02732365c1fa7e3f29e` is an ancestor of `5677d9422` (checked with `git merge-base --is-ancestor`).
- Out: no code change. The only commit is this docs-only report. Its SHA is the branch tip after push.
- `git diff --stat` for code: empty.

## Why the slice stopped (no code was written)

1. **Scope blocker, F19.** The Correct & teach view model is built in `go/internal/web/inbox/view.go:223` (`mv.Topics = ai.LeonCorrectableGuideTopics()`). It is not in the brief's §2 file list. The brief says to set `CanSuggest` in `leon_policy_form.go`, but that file only holds the Leon settings tab form (`newLeonPolicyForm`, `leon_policy_form.go:42`), not the Correct & teach view. Setting the flag needs an edit in `view.go`, which the brief's stop condition forbids ("a fix would require editing files outside §2").
2. **Tool-call budget.** The brief stops at 25 tool calls. The reads needed to confirm anchors took about 18. The full change set (handler, store, claim, template, i18n, five new PG tests) plus the §6 test runs would need well beyond 25.

## Anchor checks (all confirmed against `5677d9422`)

| Finding | Location | Observed |
|---|---|---|
| F02 | `go/internal/web/inbox/correct.go:23-27` | Handler calls `deps.loadThread(w, r, owner, id)`, not the scope-aware `loadThreadForHost`. Gap confirmed. |
| F02 hop | `go/internal/web/inbox/deps.go:147-156` | `loadThreadForHost` exists. No new deps method is needed. |
| F02 workspace gate | `go/internal/web/inbox/settings.go:72-77` | `requireWorkspaceWideSettings` exists. Not yet wired into the all-flats Guide path. |
| F10 | `go/internal/web/inbox/correct.go:70-82` | Guide save and `LogLeonCorrection` are separate calls with no transaction. Gap confirmed. |
| F09 | `go/internal/web/inbox/correct.go:88-93` | `suggest` does `GetLeonPolicy`, then `SaveLeonPolicy(p.WithTopic(...))`, a whole-row read-modify-write. Gap confirmed. |
| F09 precedence | `go/internal/web/inbox/leon_policy_store.go:26-38` | `loadEffectiveLeonPolicy` returns a flat row as a whole, replacing the workspace row. No `UpsertTopicOverride` or `EffectiveLevel` exists yet. |
| F03 | `go/internal/web/inbox/store.go:239-257` | `ClaimAutoReplyForSend` loads the effective policy but gates only on `policy.Autopilot`. It has no topic, confidence, or per-topic check. Gap confirmed. |
| F03 interface | `go/internal/web/inbox/store.go:101-102`, caller `autodraft.go:273-274` | Signature has no topic parameter. Only `correct_pg_test.go:108,112` calls it directly. No other fake claimer found in the package. |
| F03 dispatch | `go/internal/web/inbox/autodraft.go:258-270` | Captures `meta.Policy`, then runs `ai.EvaluateLevel2AutoReply`. The per-card topic check (`ai/leon_policy.go:180-210`, `TopicReason`) is advisory here. |
| Schema | `migrations_pg/00044_leon_autonomy_policy.sql` | One row per (owner, apartment or NULL), topic-as-column. No version column. Highest existing migration is `00046`, so the next would be `00047`. |
| F19 | `go/internal/web/inbox/templates/inbox.tmpl:68-80` | Topic select and both submit buttons exist. Suggest button (line 80) is unconditional. |
| F19 i18n | `go/internal/web/inbox/i18n.json:120-125`, `266-271` | Only `inbox.correct.topic.label` exists. No `inbox.correct.topic.<topic>` keys for en or cs. |

## Proposed plan for the next executor (not run)

- F09: add `UpsertTopicOverride` that runs in one tx. It locks the owner's `user_account` row with `FOR UPDATE`, seeds a flat row from the effective policy only if none exists, then updates only the one topic column through a fixed column map. Serialization comes from the lock, so no migration is needed. If a version column is preferred instead, the next migration is `00047`.
- F09 precedence: add `EffectiveLevel(workspace, apt, topic) ai.LeonLevel`. Workspace off beats apt autopilot. Use it in the claim.
- F03: add a `topic` parameter (or a topics slice from used cards) to `ClaimAutoReplyForSend`. Update `store.go:101-102`, `store.go:239`, `autodraft.go:274`, and `correct_pg_test.go:108,112`. Confidence and assignment checks belong here too.
- F02: switch `correct.go` to `deps.loadThreadForHost(w, r, h, id)`. Add the workspace gate for the all-flats path using `requireWorkspaceWideSettings`.
- F10: wrap the Guide save, policy write, and `LogLeonCorrection` in one `BeginTx`. Add `WithCorrectionTx` if it reads cleaner.
- F19: `view.go` must be in scope for `CanSuggest`. Add the four topic keys to `i18n.json` for en and cs. Switch the select to `{{t (printf "inbox.correct.topic.%s" .)}}`.

## Test commands

Not run. The brief's §6 commands were not executed because no code changed, so there are no pass or skip totals and no screenshots.

## Residual risks

- Other whole-row writers of `leon_autonomy_policy` (`settings.go` `SaveLeonPolicy` on the workspace row) are untouched by this slice.
- Assignment checks in the auto-send claim depend on the thread's effective apartment, not on a delegated-role session.

## Deviations and open questions

1. Owner or coordinator to decide: allow a small `view.go` edit for `CanSuggest` (around line 223), or move F19 to a separate slice that owns `view.go`.
2. Owner or coordinator to decide: split Slice 2 across two executor chats (Go-only F02, F03, F09, F10 first, then F19 with `view.go`), or raise the 25-call budget for one chat.
3. Migration number if a version column is used: `00047` (`00047_host_action_tokens.sql` was removed in Slice 6).
