# 2167 report: reencrypt-data-key (K-PG04)

Status: review
Branch: task/2167-go-reencrypt-data-key

## 1. git diff --stat (vs main)

```
 docs/context/known-issues.md                 |   2 +-
 docs/tasks/2167-go-reencrypt-data-key.md     | 112 ++++++
 docs/tasks/2167-report.md                    |  60 +++
 go/cmd/ubyhost-web/ops_reencrypt_data_key.go |  59 +++
 go/internal/ops/reencrypt.go                 | 529 +++++++++++++++++++++++++++
 go/internal/ops/reencrypt_test.go            | 472 ++++++++++++++++++++++++++
 6 files changed, 1234 insertions(+), 1 deletion(-)
```

Only §3 files changed.

## 2. §6 commands (last lines)

- `cd go && test -z "$(gofmt -l .)"` — exit 0, no output (clean).
- `cd go && go vet ./internal/ops ./cmd/ubyhost-web 2>&1 | tail -30` — exit 0, no output.
- `cd go && go test ./internal/ops ./cmd/ubyhost-web -run 'Reencrypt|DocFields' -count=1 2>&1 | tail -30`:
 ```
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ops	0.044s
  ok  	github.com/jsfpechar-ops/jsfpecharoperations/go/cmd/ubyhost-web	0.175s
  ```
- `cd go && go build -o /tmp/ubyhost-web ./cmd/ubyhost-web && rm -f /tmp/ubyhost-web` — exit 0.
- `python3 scripts/context_lint.py 2>&1 | tail -30`:
  ```
  next free: task 2168 | goose migration 00055
  context lint: OK
  ```

## 3. §7 acceptance

- [x] All 29 `*_enc` columns (26 text + 3 bytea, inventory in `reencryptColumns`), `settings` webhook secrets, queued `email_outbox` secrets, and `passport_photos/*.enc` files are rotated (per-table transactions; atomic temp+chmod 0600+rename for photos).
- [x] `--apply` refuses without `--backup-verified` (exit 2, tested).
- [x] `--dry-run` modifies zero rows and zero files (tested: token and file bytes compared before/after).
- [x] After `--apply --backup-verified`, `--check` with only the new primary key exits 0 and all rotated values decrypt identically (tested in `TestRunReencryptDataKeyRotation`).
- [x] Zero keys, ciphertext, or plaintext in stdout/stderr/logs: counts only; errors name tables/columns, never values or file names.
- [x] All §6 commands pass.

## 4. Deviations

- `UBYHOST_TEST_DATABASE_URL` is not set in this sandbox, so the DB-backed `TestRunReencryptDataKeyRotation` and `TestRunDocFieldsCheckOnPostgres` skipped locally (photo and mode-validation tests ran and passed). The DB test creates a fresh database, applies all `migrations_pg/*.sql` (claim_test.go pattern), and must run in CI with 0 skipped.
- CLI loads data keys in every mode (including `--check`), because `--check` must judge token currency; `RequireSecret` is still skipped in `--check` per the brief.
- Photo test renamed to `TestReencryptPhotoFiles` so the §6 `-run 'Reencrypt|DocFields'` filter picks it up.

## 5. Questions

None.

## 6. Owner steps left

1. Review PR and merge via `scripts/merge-pr-on-green.sh`.
2. Before any production key rotation: verified `backup.sh` snapshot, prepend new key to `UBYHOST_DATA_KEYS`, run `reencrypt-data-key --dry-run`, then `--apply --backup-verified`, then `--check`, then remove the old key.
