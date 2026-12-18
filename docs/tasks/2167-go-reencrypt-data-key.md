# 2167: Add `ubyhost-web reencrypt-data-key` for PostgreSQL key rotation (K-PG04)

Status: review
Depends on: none | Base commit: 88bb5cba2 | Branch: task/2167-go-reencrypt-data-key
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens | Tier: A (crypto & data at rest)

## 1. Objective

Implement `ubyhost-web reencrypt-data-key [--dry-run|--check|--apply --backup-verified]` in Go so `UBYHOST_DATA_KEYS` can be rotated safely on PostgreSQL and on `<UBYHOST_DATA_DIR>/passport_photos/*.enc` (closing `K-PG04`). Never log key material, ciphertext, or plaintext values.

## 2. Context

Hard rules (`AGENTS.md`): 2 privacy first (zero PII/keys/tokens in logs); 3 no secrets; 4 no new dependencies; 5 parameterised PostgreSQL (`pgxpool`, `$n`); 8 never push to `main`.

Verified anchors on `main`:
- `go/internal/secure/fieldcrypto.go`: already provides `(*MultiFernet).TokenIsCurrent(token string, now time.Time) bool`, `(*MultiFernet).RotateToken(token string, now time.Time) (string, error)`, and `(*MultiFernet).RotateBlob(token []byte, now time.Time) ([]byte, error)`.
- `go/cmd/ubyhost-web/ops_migrate_doc_fields.go`: CLI `init()` subcommand pattern (`if len(os.Args) > 1 && os.Args[1] == "..." { os.Exit(...) }`).
- `go/internal/ops/common.go`: `ops.Pool`, `ops.Keys`, `ops.RequireSecret`, `ops.DataDir`, `ops.Now`.
- `go/internal/passportphotos/save.go`: `PhotosDir(dataDir)` = `filepath.Join(dataDir, "passport_photos")`, files named `<guest_id><ext>.enc`, chmod `0600`.
- `go/internal/webhooks/store.go`: `settingsKeyPrefix = "webhooks_owner_"`; rows in `settings` hold JSON arrays of objects with `"secret_enc"`.
- `go/internal/mail/outbox_markers.go`: `email_outbox` rows with `state = 'queued'` may carry encrypted JSON payload keys `"claim_secret_enc"`, `"door_code_enc"`, `"entry_code_enc_1"`, `"entry_code_enc_2"`, `"entry_code_enc_3"`.

Complete PostgreSQL `*_enc` column inventory (migrations `00001`–`00054`):
- Text columns (PK `id` unless noted):
  - `apartment`: `uby_ws_password_enc`, `entry_code_enc`
  - `apartment_entry_code`: `code_enc`
  - `cleaning_code`: `pin_enc`
  - `cleaning_event`: `notes_enc`
  - `cleaner_turnover_state` (PK `cleaning_event_id`): `issue_note_enc`
  - `door_code`: `pin_enc`
  - `guest`: `doc_number_enc`, `visa_number_enc`, `signature_png_enc`, `fee_host_reason_enc`, `birth_date_enc`, `res_street_enc`, `res_city_enc`
  - `guest_form_draft`: `fields_enc`
  - `legal_entity`: `signature_png_enc`
  - `lock_account`: `password_enc`, `access_token_enc`, `refresh_token_enc`
  - `push_subscription`: `endpoint_enc`, `p256dh_enc`, `auth_enc`
  - `stay_fee_adjustment`: `reason_enc`
  - `stay_fee_filing`: `payload_enc`
  - `submission`: `request_xml_enc`
  - `user_account`: `totp_secret_enc`
- Bytea columns (PK `id`):
  - `stay_fee_filing`: `pdf_enc`, `csv_enc`
  - `guest_inbox`: `payload_enc`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/ops/reencrypt.go` | create | `ReencryptConfig`, `RunReencryptDataKey` rotating all DB columns, `settings` webhook secrets, queued `email_outbox` payloads, and passport photo `.enc` files |
| `go/internal/ops/reencrypt_test.go` | create | DB + photo unit tests: `--check`, `--dry-run`, `--apply` refused without `--backup-verified`, full key rotation from old key to new primary key + `--check` passes after |
| `go/cmd/ubyhost-web/ops_reencrypt_data_key.go` | create | `init()` wiring for `ubyhost-web reencrypt-data-key` following `ops_migrate_doc_fields.go` |
| `docs/context/known-issues.md` | edit | Mark `K-PG04` closed pointing to `go/internal/ops/reencrypt.go` |
| `docs/tasks/2167-report.md` | create | Report (§9) |

No other file may change.

## 4. Steps

1. Read `go/internal/ops/docfields.go`, `go/internal/ops/docfields_test.go`, `go/internal/ops/common.go`, `go/cmd/ubyhost-web/ops_migrate_doc_fields.go`, and `go/internal/secure/fieldcrypto.go` to match conventions and test pool setup.
2. Create `go/internal/ops/reencrypt.go`:
   - `type ReencryptConfig struct { DryRun, Check, Apply, BackupVerified bool }`
   - Validate mode: exactly one of `Check`, `DryRun`, `Apply` (default `DryRun` if none). If `Apply && !BackupVerified`, return exit code `2` with an error requiring `--backup-verified` (confirming a fresh encrypted `pg_dump` backup exists before mutating ciphertext).
   - Call `RequireSecret(getenv)` when not `--check`, and require `mf != nil`.
   - For each table in the §2 inventory: scan non-null/non-empty encrypted values, count `scanned` and `stale` (`!mf.TokenIsCurrent(tok, now)`). In `Apply` mode, rotate inside a transaction per table using `mf.RotateToken` (text) or `mf.RotateBlob` (bytea), failing immediately without partial commit if any token cannot be decrypted.
   - Rotate `settings` rows where `key LIKE 'webhooks_owner_%'` (parse JSON array, rotate non-empty `secret_enc` fields, write back in tx).
   - Rotate `email_outbox` rows where `state = 'queued'` (parse JSON map, rotate non-empty `claim_secret_enc`, `door_code_enc`, `entry_code_enc_1..3` keys, write back in tx).
   - Rotate regular `*.enc` files in `passportphotos.PhotosDir(DataDir(getenv))` using `mf.RotateBlob` and atomic temp-file + `Chmod(0600)` + `os.Rename` in `Apply` mode.
   - Print counts only (tables/rows/files scanned and stale/rotated — never print values, keys, or filenames containing PII). In `--check` mode, return exit code `1` if any stale token remains, else `0`.
3. Create `go/cmd/ubyhost-web/ops_reencrypt_data_key.go` mirroring `ops_migrate_doc_fields.go` with flags `--dry-run`, `--check`, `--apply`, `--backup-verified`.
4. Create `go/internal/ops/reencrypt_test.go` covering:
   - Seeding ciphertext encrypted with `oldKey` across representative text (`guest.doc_number_enc`, `apartment_entry_code.code_enc`), bytea (`stay_fee_filing.pdf_enc`, `guest_inbox.payload_enc`), `settings` (`webhooks_owner_1`), queued `email_outbox`, and a `passport_photos/42.jpg.enc` file in `t.TempDir()`.
   - Running with `UBYHOST_DATA_KEYS = newKey + "," + oldKey`: `--check` returns exit code `1`; `--dry-run` reports stale counts and writes nothing; `--apply` without `--backup-verified` refuses with exit code `2`; `--apply --backup-verified` rotates all targets; afterwards `--check` with `newKey` alone returns exit code `0` and every stored value decrypts identically with `newKey` alone.
5. Update `K-PG04` in `docs/context/known-issues.md` to `Closed` referencing `go/internal/ops/reencrypt.go`.
6. Run §6 commands, verify clean, write `docs/tasks/2167-report.md`, set `Status: review`, commit and open a draft PR.

## 5. Do not touch

`go/internal/secure/`, `migrations_pg/`, `deploy/`, `static/`, or any web handler. Never log keys, tokens, or decrypted plaintext.

## 6. Commands

- `cd go && test -z "$(gofmt -l .)"` — prints nothing
- `cd go && go vet ./internal/ops ./cmd/ubyhost-web 2>&1 | tail -30` — exit 0
- `cd go && go test ./internal/ops ./cmd/ubyhost-web -run 'Reencrypt|DocFields' -count=1 2>&1 | tail -30` — PASS (0 skipped when `UBYHOST_TEST_DATABASE_URL` is set)
- `cd go && go build -o /tmp/ubyhost-web ./cmd/ubyhost-web && rm -f /tmp/ubyhost-web` — exit 0
- `python3 scripts/context_lint.py 2>&1 | tail -30` — `context lint: OK`

## 7. Acceptance

- [ ] All 29 `*_enc` columns, `settings` webhook secrets, queued `email_outbox` secrets, and `passport_photos/*.enc` files are rotated cleanly.
- [ ] `--apply` refuses without `--backup-verified`.
- [ ] `--dry-run` modifies zero rows and zero files.
- [ ] After `--apply --backup-verified`, `--check` with only the new primary key exits `0` and all rotated values decrypt identically.
- [ ] Zero keys, ciphertext, or plaintext appear in stdout/stderr/logs.
- [ ] All §6 commands pass.

## 8. Stop and ask

Stop and write the report if: any excerpt is not found; a test fails twice; you reach 25 tool calls or ~50k tokens; a new dependency seems needed; a file outside §3 needs changing; §5 would be touched; or a step is unclear.

## 9. Report

Write `docs/tasks/2167-report.md` (<= 600 tokens) and set `Status: review`: (1) `git diff --stat`, (2) each §6 command + last 5 output lines, (3) §7 ticked, (4) deviations, (5) questions, (6) owner steps left.

## Risk list (for the reviewer)

- `go/internal/ops/reencrypt.go` (table/column completeness, transaction atomicity, zero secret logging, atomic photo rename)
- `go/cmd/ubyhost-web/ops_reencrypt_data_key.go` (CLI guardrails)

## Owner steps

1. Review PR and merge via `scripts/merge-pr-on-green.sh`.
2. Before any future production key rotation: take a verified `backup.sh` snapshot, prepend the new key to `UBYHOST_DATA_KEYS`, run `reencrypt-data-key --dry-run`, then `--apply --backup-verified`, then `--check`, then remove the old key.
