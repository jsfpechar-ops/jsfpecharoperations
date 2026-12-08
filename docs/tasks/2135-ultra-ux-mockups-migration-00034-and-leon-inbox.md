# 2135: `Ultra` UX HTML Mockups, Migration `00034` & Leon Inbox AI Engine (5 Guide Upgrades + 2-Model Gate)

Status: review
Depends on: 2134 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

1. Deliver light-mode HTML UX mockups (`docs/design/mockup/ubyhost-ultra-inbox-v1.html` and `docs/design/mockup/ubyhost-ultra-calendar-v1.html`, desktop `1280 px` + phone `390 px` views) matching `docs/design/design-system.md` (Wolt sand neutrals, Manrope, coral as signal only) for visual sign-off before UI briefs `2136`–`2138`.
2. Create additive migration `migrations_pg/00034_inbox_and_guide_defaults.sql` (`inbox_thread`, `inbox_message`, workspace-level Guide default cards `guide_item.apartment_id IS NULL`, and workspace Leon tone setting), update `goose_statements_golden.json`, and register `inbox_message.state` in `go/internal/statemachine/tables.go`.
3. Upgrade **Leon** (`go/internal/web/ai/`) for OTA Inbox use with all 5 Hostex-inspired upgrades:
   - Workspace default cards merged beneath property cards (`apartment_id IS NULL`, property wins on conflict).
   - Live non-PII `<stay_context>` block (dates, channel, check-in form status + permanent URL, door-code state without PIN digits, same-day turnaround booleans).
   - Per-workspace host tone preference (e.g. Czech `vykani`/`tykani`, `friendly`/`formal`).
   - 1-tap **"Save to Guide" ("Teach AI")** distillation helper (`DistillGuideCard`) turning a host's manual answer into a structured card proposal (`This flat` / `All flats`).
   - **Level 2 Safe Auto-Reply Gate:** Only auto-sends when `kind == "answer"`, `upset == false`, `LeonValidate` passes, `host_summary == ""`, topic is in the safe allowlist (`wifi`, non-code `arrival`, `kitchen`, `heating`, `trash`, `checkout`, `area`), AND a second lightweight verification call approves; everything else stays Level 1 draft-only.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: Light mode only (#6), never expose door/entry PIN digits or passport numbers in prompts (#2), deterministic `LeonValidate` must never weaken, `goose_statements_golden.json` and `statemachine/tables.go` must stay green.

Exact anchors (verify before editing):
- `go/internal/web/ai/leon_core.go:289`: `func LeonGuideBlock(cards []LeonCard, propertyName string) string {`
- `go/internal/web/ai/leon_core.go:333`: `func LeonSystemBlocks(cards []LeonCard, propertyName string) []string {`
- `go/internal/statemachine/tables.go:121`: `"submission.state": {`
- `docs/design/mockup/ubyhost-redesign-v2.html`: reference for CSS tokens & visual look

## 3. Files

| Path | Action | What |
|---|---|---|
| `docs/design/mockup/ubyhost-ultra-inbox-v1.html` | create | Standalone light-mode HTML mockup of `Ultra` Inbox (3-pane desktop 1280px + 390px phone preview) with Leon Draft card, clickable source chips, inline compliance timeline pills, Save-to-Guide bar, and Stay/UbyPort rail |
| `docs/design/mockup/ubyhost-ultra-calendar-v1.html` | create | Standalone light-mode HTML mockup of `Ultra` Calendar ARI (multi-property desktop 1280px + Airbnb-minimal 390px vertical month preview) with UbyPort booking dots & right-side ARI edit panel |
| `migrations_pg/00034_inbox_and_guide_defaults.sql` | create | Additive tables `inbox_thread`, `inbox_message` (`draft/approved/sending/sent/failed`), `workspace_leon_settings` (`owner_user_id`, `tone`, `czech_addressing`, `auto_reply_level`), plus nullable `guide_item.owner_user_id` & `guide_item.apartment_id DROP NOT NULL` for workspace default cards |
| `go/internal/schema/testdata/goose_statements_golden.json` | edit | Add exact SHA-256 statement hashes for `00034_inbox_and_guide_defaults.sql` |
| `go/internal/statemachine/tables.go` | edit | Add alphabetical `inbox_message.state` (`draft/approved/sending/sent/failed`) |
| `go/internal/web/ai/leon_inbox.go` | create | `InboxStayContext` (strictly non-PII, compile-time absent PIN/passport fields), `MergeWorkspaceAndPropertyCards`, `LeonInboxSystemBlocks`, `LeonInboxDraft`, `EvaluateLevel2AutoReply` (with second-model verifier interface + safe topic allowlist), and `DistillGuideCard` ("Save to Guide") |
| `go/internal/web/ai/leon_inbox_test.go` | create | Rigorous tests: workspace-default merge & property override precedence; `<stay_context>` never leaks PIN/passport fields; tone block rendering (`vykani`/`tykani`); Level 2 auto-reply rejects `ask_host`, `upset=true`, `emergency`, `host_summary!=""`, non-allowlisted topic (`rules`/`emergency`), `LeonValidate` failure, or 2nd-model disagreement, and approves ONLY clean allowlisted answers; `DistillGuideCard` schema validation |

## 4. Steps

1. Create `docs/design/mockup/ubyhost-ultra-inbox-v1.html` and `docs/design/mockup/ubyhost-ultra-calendar-v1.html` matching UbyHost's exact Wolt sand palette (`#faf8f5`, `#ffffff`, coral `#e8593c` signal only, Manrope font, `12px` radius, `1px` hairline borders, no money metrics, desktop + 390px phone preview switch).
2. Create `migrations_pg/00034_inbox_and_guide_defaults.sql`:
   - `inbox_thread(id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, apartment_id bigint REFERENCES apartment(id) ON DELETE SET NULL, reservation_id bigint REFERENCES reservation(id) ON DELETE SET NULL, provider text NOT NULL, external_thread_id text NOT NULL, channel_name text NOT NULL DEFAULT '', guest_display_name text NOT NULL DEFAULT '', is_inquiry boolean NOT NULL DEFAULT false, is_closed boolean NOT NULL DEFAULT false, needs_host boolean NOT NULL DEFAULT false, last_message_at text NOT NULL, created_at text NOT NULL, updated_at text NOT NULL)` + unique `(owner_user_id, provider, external_thread_id)`.
   - `inbox_message(id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, thread_id bigint NOT NULL REFERENCES inbox_thread(id) ON DELETE CASCADE, owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE, external_message_id text NOT NULL DEFAULT '', sender text NOT NULL CHECK (sender IN ('guest','host','leon')), body text NOT NULL, state text NOT NULL DEFAULT 'sent' CHECK (state IN ('draft','approved','sending','sent','failed')), leon_kind text NOT NULL DEFAULT '', leon_sources_json text NOT NULL DEFAULT '[]', leon_upset boolean NOT NULL DEFAULT false, leon_host_summary text NOT NULL DEFAULT '', last_error text NOT NULL DEFAULT '', created_at text NOT NULL, sent_at text)`.
   - `workspace_leon_settings(owner_user_id bigint PRIMARY KEY REFERENCES user_account(id) ON DELETE CASCADE, tone text NOT NULL DEFAULT 'friendly' CHECK (tone IN ('friendly','formal')), czech_addressing text NOT NULL DEFAULT 'vykani' CHECK (czech_addressing IN ('vykani','tykani')), auto_reply_level integer NOT NULL DEFAULT 1 CHECK (auto_reply_level IN (1,2)), updated_at text NOT NULL)`.
   - Additive alter on `guide_item`: `ALTER TABLE public.guide_item ADD COLUMN IF NOT EXISTS owner_user_id bigint REFERENCES public.user_account(id) ON DELETE CASCADE;` and `ALTER TABLE public.guide_item ALTER COLUMN apartment_id DROP NOT NULL;` (keep all existing rows intact and backward compatible!).
3. Update `go/internal/schema/testdata/goose_statements_golden.json` and `go/internal/statemachine/tables.go` (`inbox_message.state`).
4. Implement `go/internal/web/ai/leon_inbox.go` and exhaustive tests in `leon_inbox_test.go`. Ensure existing `leon_core.go` tests remain 100% green and untouched in behavior.
5. Run §6 commands and commit each step (`2135 step k`).

## 5. Do not touch

- Existing `leon_prompt.txt`, `leon_prompt_access.txt`, and guest-guide Leon behavior (add inbox extensions in `leon_inbox.go` without weakening existing guardrails).

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/web/ai/... ./internal/schema/... ./internal/statemachine/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/web/ai/... ./internal/schema/... ./internal/statemachine/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] Both light-mode HTML mockups exist in `docs/design/mockup/` and adhere strictly to `docs/design/design-system.md`.
- [ ] `migrations_pg/00034_inbox_and_guide_defaults.sql` is additive and `go test ./internal/schema/...` + `./internal/statemachine/...` pass.
- [ ] Workspace-default cards merge cleanly beneath property cards with property winning on same kind/title.
- [ ] `EvaluateLevel2AutoReply` fails closed on every unsafe condition (`upset`, `ask_host`, `emergency`, `host_summary`, non-allowlisted topic, `LeonValidate` error, 2nd-model veto).
- [ ] All §6 commands pass cleanly with `-race`.

## 8. Stop and ask

- Any anchor in §2 not found verbatim.
- Any existing `go/internal/web/ai` test regresses.

## 9. Report

Write `docs/tasks/2135-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
