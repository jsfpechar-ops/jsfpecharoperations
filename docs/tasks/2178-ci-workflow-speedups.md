# 2178: CI workflow speedups (Postgres tmpfs, Go/Playwright caches, sharded Go & layout-lint)

Status: review
Depends on: none | Base commit: 3286e4839 | Branch: task/2178-ci-workflow-speedups
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Cut CI wall-clock time from ~13 min to ~3 min with zero loss in test coverage by tuning the ephemeral CI Postgres service (`tmpfs` + `fsync=off`), adding Go and Playwright caches, and sharding `go` (4 shards + `go` gate job) and `go-layout-lint` (3 shards, one per browser test file).

## 2. Context

- Latest green `main` CI run took 12m 55s: `go` took 12m 24s (`go test ./... -count=1` = 11m 54s) and `go-layout-lint` took 7m 43s (pytest = 6m 20s, Playwright install = 35s).
- `scripts/merge-pr-on-green.sh` defaults `MERGE_GUARD_REQUIRED=go` and checks `.check_runs[]|select(.name=="go")|.conclusion`, and `scripts/merge-guard-lib.sh` allows `go` to be `skipping` when only `docs/tasks/*` changed. Therefore a job literally named `go` MUST remain in `.github/workflows/ci.yml` as the aggregator over `go-test` shards (skipped when `needs.changes.outputs.code != 'true'`).
- `.github/workflows/security.yml` runs `zizmor`: every `uses:` MUST be pinned to a full 40-char commit SHA and workflow `permissions:` MUST stay `contents: read`.
- Pinned SHAs verified on GitHub:
  - `actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0`
  - `actions/cache@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0`
- Verbatim anchors in `.github/workflows/ci.yml`:
  - `go:` starts around line 54 with `runs-on: ubuntu-latest`, `needs: changes`, `if: needs.changes.outputs.code == 'true'`.
  - `go-layout-lint:` starts around line 96 with `python -m pytest tests/test_go_pages_layout_lint_browser.py tests/test_phase3_guide_layout_browser.py tests/test_ultra_pages_layout_lint_browser.py`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `.github/workflows/ci.yml` | edit | Add Postgres tmpfs + non-durable tuning, Go/Playwright caches, 4-shard `go-test` + `go` aggregator, and 3-shard `go-layout-lint`. |

No other file may change.

## 4. Steps

1. **Tune Postgres service containers** in both `go-test` and `go-layout-lint`:
   - Add `POSTGRES_INITDB_ARGS: "--nosync"` under `services.postgres.env`.
   - Append `--tmpfs /var/lib/postgresql/data:rw,noexec,nosuid,size=1g` to `services.postgres.options`.
   - Add a step before tests to disable durability on the throwaway Postgres 17 instance:
     ```bash
     psql "$UBYHOST_TEST_DATABASE_URL" -v ON_ERROR_STOP=1 \
       -c "ALTER SYSTEM SET fsync = off;" \
       -c "ALTER SYSTEM SET synchronous_commit = off;" \
       -c "ALTER SYSTEM SET full_page_writes = off;" \
       -c "SELECT pg_reload_conf();"
     ```
2. **Add Go caching** to both `go-test` and `go-layout-lint` right after `actions/checkout`:
   ```yaml
   - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
     with:
       go-version-file: go/go.mod
       cache: true
       cache-dependency-path: go/go.sum
   ```
3. **Replace the single `go` job with `go-test` (4-shard matrix) + `go` (aggregator gate):**
   - `go-test` has `strategy: { fail-fast: false, matrix: { shard: [1, 2, 3, 4] } }`.
   - Shard 1 runs `gofmt -l .`, `go vet ./...`, `go build ./cmd/ubyhost-web`, `node --test tests/test_passkeys_client.cjs`, `bash scripts/test_merge_guard_lib.sh`, plus `go test -count=1 ./internal/web/ai/... ./internal/web/stayfees/... ./internal/web/staydetail/... ./internal/web/stays/...`.
   - Shard 2 runs `go test -count=1 ./internal/web/auth/... ./internal/web/properties/... ./internal/web/exports/...`.
   - Shard 3 runs `go test -count=1 ./internal/ubyport/... ./internal/doorcodes/... ./internal/web/guest/... ./internal/web/cleaning/...`.
   - Shard 4 dynamically computes all remaining packages so no new package can ever be missed:
     ```bash
     pkgs=$(go list ./... | grep -Ev '/internal/web/(ai|stayfees|staydetail|stays|auth|properties|exports|guest|cleaning)(/|$)|/internal/(ubyport|doorcodes)(/|$)')
     go test -count=1 $pkgs
     ```
   - Keep a lightweight `go` job:
     ```yaml
     go:
       runs-on: ubuntu-latest
       needs: [changes, go-test]
       if: always() && needs.changes.outputs.code == 'true'
       timeout-minutes: 5
       steps:
         - name: Check all Go test shards passed
           run: |
             if [ "${{ needs.go-test.result }}" != "success" ]; then
               echo "go-test shards failed (${{ needs.go-test.result }})" >&2
               exit 1
             fi
     ```
4. **Shard `go-layout-lint` into 3 parallel matrix jobs** (`fail-fast: false`):
   - Matrix entries:
     - `{ shard: pages, test_file: tests/test_go_pages_layout_lint_browser.py }`
     - `{ shard: guide, test_file: tests/test_phase3_guide_layout_browser.py }`
     - `{ shard: ultra, test_file: tests/test_ultra_pages_layout_lint_browser.py }`
   - Add Playwright browser cache before install:
     ```yaml
     - name: Cache Playwright Chromium
       id: pw-cache
       uses: actions/cache@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0
       with:
         path: ~/.cache/ms-playwright
         key: playwright-chromium-${{ runner.os }}-${{ hashFiles('tests/requirements.txt') }}
     - name: Install Playwright test dependencies
       run: |
         python -m pip install -r tests/requirements.txt
         if [ "${{ steps.pw-cache.outputs.cache-hit }}" != "true" ]; then
           python -m playwright install --with-deps chromium
         else
           python -m playwright install-deps chromium
         fi
     ```
   - Run `python -m pytest "${{ matrix.test_file }}" -q -rs --junitxml=/tmp/go-layout-lint.xml`.
   - Upload screenshots with unique artifact name `go-layout-lint-shots-${{ matrix.shard }}`.
5. Validate YAML syntax and run `scripts/context_lint.py` and `scripts/test_merge_guard_lib.sh`.

## 5. Do not touch

- Do not touch `go/`, `tests/`, `scripts/`, or any workflow file other than `.github/workflows/ci.yml`.
- Do not skip, disable, or relax any Go test, layout-lint assertion, or `--no-skips` check.
- Do not use unpinned action tags (violates `zizmor` in `security.yml`).

## 6. Commands

```bash
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ci.yml'))" && echo "YAML OK" 2>&1 | tail -30
bash scripts/test_merge_guard_lib.sh 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `.github/workflows/ci.yml` parses as valid YAML and uses 40-char pinned SHAs for every `uses:`.
- [ ] Every Go package in `go list ./...` is covered by exactly one `go-test` shard (shards 1–3 explicit, shard 4 complement).
- [ ] A job literally named `go` gates `go-test` and is skipped when `changes.outputs.code != 'true'`.
- [ ] `go-layout-lint` runs all 3 browser test files in parallel with cached Chromium and distinct screenshot artifact names.
- [ ] Both `go-test` and `go-layout-lint` run Postgres on `tmpfs` with `fsync=off`, `synchronous_commit=off`, `full_page_writes=off`.
- [ ] `python3 scripts/context_lint.py` and `bash scripts/test_merge_guard_lib.sh` pass.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`, see executor.md);
- a new dependency seems needed;
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2178-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `.github/workflows/ci.yml` — verify shard 4's `grep -Ev` regex matches shards 1–3 exactly (no skipped packages) and `zizmor` in `security.yml` stays green on the PR.

## Owner steps

1. Open the PR for `task/2178-ci-workflow-speedups` and watch the `CI` and `Security` (zizmor) checks turn green.
2. Confirm in the `CI` run that total wall-clock time drops to ~3 min and all 4 `go-test` shards + `go` + 3 `go-layout-lint` shards pass with 0 skipped.
3. Merge via `scripts/merge-pr-on-green.sh`.
