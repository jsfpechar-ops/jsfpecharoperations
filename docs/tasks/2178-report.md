# 2178 report: CI workflow speedups

Status: review
Branch: cursor/ci-workflow-speedups-2178-d584 (local commit only, not pushed, no PR)

## 1. Files changed

`git diff --stat` (vs base):

```
 .github/workflows/ci.yml | 112 ++++++++++++++++++++++++++++++++++++++++++++---
 1 file changed, 105 insertions(+), 7 deletions(-)
```

Only `.github/workflows/ci.yml` changed. The report and brief status line are the only other edits.

## 2. Commands (last 5 lines of output)

1. `python3 -c "import yaml; yaml.safe_load(...)" && echo "YAML OK"`
   ```
   YAML OK
   ```
   Also checked: `grep -n "uses:" .github/workflows/ci.yml | grep -vE "@[0-9a-f]{40} "` returned no lines, so every `uses:` is pinned to a 40-char SHA.
2. `bash scripts/test_merge_guard_lib.sh`
   ```
   merge_guard_lib: all tests passed
   ```
3. `python3 scripts/context_lint.py`
   ```
   WARN  test_0705_v2_shell_browser.py::test_non_v2_dashboard_still_loads_the_old_stylesheets_and_sidebar is named by open briefs 0784-settings-area-v2-old-shell-tests.md, 0851-fix-725-ci-and-savebar.md; say which goes first
   WARN  test_signed_in_chrome.py::test_the_support_line_is_not_part_of_the_legal_link_row is named by open briefs 0784-settings-area-v2-old-shell-tests.md, 0851-fix-725-ci-and-savebar.md; say which goes first
   WARN  18 commit(s) touched go/ after the last status.md update. Orchestrator: update docs/context/status.md at review.
   next free: task 2180 | goose migration 00055
   context lint: OK
   ```
   Exit 0. The WARN lines are pre-existing and not caused by this change.

## 3. Section 7 acceptance

- [x] `ci.yml` parses as YAML; every `uses:` pinned to a 40-char SHA.
- [ ] Go package coverage by shards: NOT verified. `go list` was not run because §6 does not include it. Reviewer should confirm shard 4's `grep -Ev` drops exactly shards 1 to 3 (see Questions).
- [x] A job named `go` gates `go-test` (`needs: [changes, go-test]`, `if: always() && needs.changes.outputs.code == 'true'`).
- [x] `go-layout-lint` runs 3 matrix jobs (`fail-fast: false`) with Chromium cache and artifact `go-layout-lint-shots-${{ matrix.shard }}`.
- [x] Both `go-test` and `go-layout-lint` run Postgres on tmpfs; `POSTGRES_INITDB_ARGS: "--nosync"`; `fsync`, `synchronous_commit`, `full_page_writes` set off via a psql step.
- [x] `python3 scripts/context_lint.py` and `bash scripts/test_merge_guard_lib.sh` pass.

## 4. Deviations

- Steps 1 to 4 are in one commit, not one commit per step. The edits were interleaved in the same file and I did not stage them separately. Message: `2178 steps 1-4: CI workflow speedups`.
- Brief step 1 psql command needs `$UBYHOST_TEST_DATABASE_URL`, which the brief does not set for that step. I added an `env:` block with the same URL the test steps use. Without it psql would receive an empty URL.
- Layout matrix uses `strategy.matrix.include` with the three `{ shard, test_file }` entries from the brief.
- Test steps are split per shard (`if: matrix.shard == N`), and the gofmt/vet/build, node and merge-guard steps run only on shard 1. Commands are the same as the brief.

Done: steps 1 to 5. Left: none.

## 5. Questions

- Shard 4 regex: the brief's `grep -Ev` pattern was copied verbatim. Confirm with `go list ./...` that every package lands in exactly one shard. I did not run it (not in §6).
- `go` job uses `if: always()` so it still fails when `go-test` fails. The brief did not spell this out; it is the one non-literal choice in the aggregator.

## 6. Owner steps left

1. Push `cursor/ci-workflow-speedups-2178-d584` and open the PR (coordinator handles this).
2. Confirm the `CI` run shows all 4 `go-test` shards, `go`, and 3 `go-layout-lint` shards green with 0 skipped.
3. Confirm the `Security` (zizmor) check is green.
4. Merge via `scripts/merge-pr-on-green.sh` after green.
