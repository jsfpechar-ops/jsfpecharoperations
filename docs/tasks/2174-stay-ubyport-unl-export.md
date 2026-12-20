# 2174: Download UbyPort UNL file per stay as manual upload fallback

Status: review
Depends on: none | Base commit: origin/main | Branch: cursor/stay-ubyport-unl-export-16af
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Let the host download one stay as a UbyPort UNL file (Příloha č. 3, Windows-1250, CRLF) and upload it in UbyPort by hand, when the automatic filing is not possible. This gives a fallback path that does not depend on the SOAP filing.

## 2. Context

- Format: Czech Police Příloha č. 3 (`https://archiv.policie.gov.cz/soubor/ubyportpr3-pdf.aspx`). Record A is the apartment, record U is one per non-Czech guest.
- Field formatting mirrors `go/internal/ubyport/request.go` (`pyUpper`, `normaliseZip`, `truncRunes`, residence formatting).
- Auth, workspace ownership, guest decryption (`hydrate`) and audit follow `go/internal/web/exports/submissions.go` (`StayReceiptsHandler`) and `housebook.go`.
- No new dependencies: `golang.org/x/text` is already in `go.mod`.

## 3. Files

| Path | Action | What |
|---|---|---|
| go/internal/ubyport/unl.go | create | `BuildUNL`, Record A and Record U, CP1250 encoding |
| go/internal/ubyport/unl_test.go | create | field counts, CRLF, diacritics round trip, sanitization, CZE skip, lengths |
| go/internal/ubyport/request.go | edit | extract `formatResidence(g Guest)` so UNL and SOAP share one residence rule |
| go/internal/web/exports/unl.go | create | `StayUNLHandler`, `GET /reservations/{id}/ubyport.unl` |
| go/internal/web/exports/unl_test.go | create | signed out 303, foreign/missing 404, owner 200, CP1250 body, audit row |
| go/internal/web/exports/routes.go | edit | register the route |
| go/internal/web/exports/routes_inventory_test.go | edit | add the route to the expected inventory |
| go/cmd/ubyhost-web/register_web_exports_test.go | edit | add the route to the mux registration check |
| go/internal/web/staydetail/i18n.json | edit | `stay.detail.download_unl` in cs, en, vi |
| go/internal/web/staydetail/i18n_keys.txt | edit | add the key |
| go/internal/web/staydetail/templates/stay_detail.tmpl | edit | menu link and filed-by-hand link |
| go/internal/web/staydetail/templates/comfy/stay_detail_comfy.tmpl | edit | menu link |
| go/internal/web/staydetail/templates/comfy/stay_detail_comfy_lower.tmpl | edit | filed-by-hand link |
| docs/tasks/2174-stay-ubyport-unl-export.md | create | this brief |
| docs/tasks/2174-report.md | create | executor report |

No other file may change.

## 4. Steps

1. Create `unl.go` and `unl_test.go` in `internal/ubyport` (Record A: 16 fields, Record U: 16 fields per non-CZE guest, CRLF, Windows-1250 via `encoding.ReplaceUnsupported`).
2. Extract `formatResidence` in `request.go`; golden tests must stay green.
3. Create `internal/web/exports/unl.go` and its test; register the route in `routes.go`, the inventory test and the mux check.
4. Add the i18n key in cs, en and vi, and the links in the templates.
5. Run the Go test set with `UBYHOST_TEST_DATABASE_URL` set, then `python3 scripts/context_lint.py`.
6. Write the report, set `Status: review`, commit. Do not push or open a PR.

## 5. Do not touch

- Anything outside `go/` and `docs/tasks/` for this brief.
- Hard rules from AGENTS.md: no guest PII in logs or audit detail, no new dependency, no SQL outside the existing helpers, light mode only.

## 6. Commands

```bash
cd go && go test ./internal/ubyport/... ./internal/web/exports/... ./internal/web/staydetail/... ./cmd/ubyhost-web -run TestExportRoutesRegistered 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance

- [x] `BuildUNL` outputs valid CP1250 CRLF `.unl` with 16-field Record A (`A|2|...`) and 16-field Record U (`U|...`) per non-Czech guest.
- [x] `GET /reservations/{id}/ubyport.unl` enforces login, workspace ownership, `Cache-Control: no-store`, and logs `unl_exported`.
- [x] Stay detail page shows the UNL download link in `...` (when `.GuestRows` is non-empty) and in the manual-filing card.
- [x] `go test` and `python3 scripts/context_lint.py` pass.

## 8. Stop and ask

Stop if an excerpt is missing, a test fails twice, or a file outside §3 needs a change.

## 9. Report

See `docs/tasks/2174-report.md`.
