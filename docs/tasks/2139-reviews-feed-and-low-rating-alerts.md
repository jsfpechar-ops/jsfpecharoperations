# 2139: Guest Reviews Feed, Leon Draft Replies & Low-Rating Morning Brief Alerts (`go/internal/web/reviews/`)

Status: review
Depends on: 2136 | Base commit: 0e12117af | Branch: cursor/pms-whitelabel-nextpax-plan-074c
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Build the **Reviews** view (`GET /reviews`, `POST /reviews/{id}/reply`, `POST /reviews/{id}/draft`) gated behind `billing.Capabilities.HasReviews`:
1. Ingest Channex `review` and `updated_review` webhooks + `ListReviews` into a clean additive migration `migrations_pg/00035_pms_reviews.sql` (`pms_review`), raising an `agent_exception` (`pms_low_review`) whenever a review scores `< 4.0 / 5` (Airbnb) or `< 8.0 / 10` (Booking.com) so it surfaces in `Today` and Morning Brief.
2. Provide a calm `Needs reply` / `Published` UI extending `host_page.html`, displaying category scores, stay link, Leon-drafted reply in the guest's language, and one coral `[Post reply]` button calling Channex `ReplyReview`.

## 2. Context

Plan: `docs/plans/pms-whitelabel-channex-20261208.md`.
Hard rules: Additive migration + `goose_statements_golden.json` update (#5), zero PII logged (#2), `docs/design/design-system.md` compliance (light mode, tokens only, no inline styles, works without JS, CS/EN parity, zero em dashes), cross-tenant `404`.

Exact anchors (verify before editing):
- `go/internal/schema/testdata/goose_statements_golden.json`: end of `"files"` map (after `00034_inbox_and_guide_defaults.sql`)

## 3. Files

| Path | Action | What |
|---|---|---|
| `migrations_pg/00035_pms_reviews.sql` | create | Additive `pms_review` table (`id`, `owner_user_id`, `apartment_id`, `reservation_id`, `provider`, `external_review_id`, `ota_name`, `overall_score`, `score_scale`, `scores_json`, `reviewer_name`, `content`, `draft_reply`, `reply_text`, `is_replied`, `received_at`, `replied_at`, `created_at`, `updated_at`) + unique `(owner_user_id, provider, external_review_id)` |
| `go/internal/schema/testdata/goose_statements_golden.json` | edit | Add SHA-256 statement hashes for `00035_pms_reviews.sql` |
| `go/internal/web/reviews/store.go` | create | Tenant-scoped `UpsertReview` (detects low rating `<4/5` or `<8/10` and raises `agent_exception` `pms_low_review`), `ListReviews`, `SaveDraft`, `MarkReplied` |
| `go/internal/web/reviews/handlers.go` | create | `GET /reviews` (`tab=needs_reply|published`), `POST /reviews/{id}/draft` (Leon draft via `aigateway`), `POST /reviews/{id}/reply` (CSRF, calls Channex `ReplyReview` outside DB tx, updates `is_replied=true`) |
| `go/internal/web/reviews/i18n.json` | create | CS & EN keys (100% parity, zero em dashes) |
| `go/internal/web/reviews/templates/reviews.tmpl` | create | Light-mode Wolt-calm review cards extending `host_page.html` |
| `go/internal/web/reviews/reviews_test.go` | create | Tests: cross-tenant `404`, non-Ultra `404`, CSRF check, low-rating threshold (`3.5/5` and `7.5/10` trigger exception; `4.5/5` and `9.0/10` do not), idempotent `UpsertReview`, reply calls provider outside tx, CS/EN parity, zero inline styles |
| `go/cmd/ubyhost-web/register_web_reviews.go` | create | Mount `/reviews*` routes via `registerRoutes` |

## 4. Steps

1. Create `migrations_pg/00035_pms_reviews.sql` and update `go/internal/schema/testdata/goose_statements_golden.json` (verify `go test ./internal/schema/...`).
2. Implement `go/internal/web/reviews/store.go`, `handlers.go`, `i18n.json`, `templates/reviews.tmpl`, and `go/cmd/ubyhost-web/register_web_reviews.go`.
3. Write thorough tests in `go/internal/web/reviews/reviews_test.go` covering all acceptance criteria.
4. Run §6 commands and commit each step (`2139 step k`).

## 5. Do not touch

- Existing `Standard`/`Max` routes or templates.

## 6. Commands

```bash
cd go && GOTOOLCHAIN=auto go test -race -v ./internal/web/reviews/... ./internal/schema/... ./cmd/ubyhost-web/... 2>&1 | tail -30
cd go && GOTOOLCHAIN=auto go vet ./internal/web/reviews/... ./cmd/ubyhost-web/... 2>&1 | tail -20
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance criteria

- [ ] `migrations_pg/00035_pms_reviews.sql` passes `go test ./internal/schema/...`.
- [ ] Low ratings (`<4/5` or `<8/10`) raise `pms_low_review` exception; high ratings do not.
- [ ] Cross-tenant `404`, non-Ultra `404`, CSRF check, CS/EN parity, zero inline styles, `-race` clean.

## 8. Stop and ask

- Any anchor not found or test fails twice after one fix attempt.

## 9. Report

Write `docs/tasks/2139-report.md` (<= 600 tokens): files changed, §6 command tails, §7 ticked, deviations. Set `Status: review`.
