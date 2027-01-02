# Report 2183: go-layout-lint aggregator job

Status: review
Branch: task/2183-ci-go-layout-lint-aggregator (base: main)

## 1. Files changed

- `.github/workflows/ci.yml`: 16 insertions, 1 deletion
- `docs/tasks/2183-report.md` (this file)

## 2. Commands (last 5 lines of output)

Command: `python3 -c 'import yaml; ... print("OK:", list(jobs.keys()))'`

```
OK: ['changes', 'go-test', 'go', 'go-layout-lint-shard', 'go-layout-lint', 'shellcheck', 'docker', 'caddy', 'context', 'secrets']
```

Command: `python3 scripts/context_lint.py`

```
WARN  scripts/e2e/seed_parity_guest.py is named by open briefs 2059-...; say which goes first
WARN  test_0705_v2_shell_browser.py::test_non_v2_dashboard_still_loads_the_old_stylesheets_and_sidebar is named by open briefs 0784-..., 0851-...; say which goes first
WARN  test_signed_in_chrome.py::test_the_support_line_is_not_part_of_the_legal_link_row is named by open briefs 0784-..., 0851-...; say which goes first
next free: task 2187 | goose migration 00055
context lint: OK
```

The WARN lines are existing notices about open briefs that name the same files. They are not failures.

## 3. Acceptance (§7)

- [x] Matrix job renamed to `go-layout-lint-shard`, with the `pages`, `guide` and `ultra` shards intact.
- [x] Aggregator job `go-layout-lint` added with `needs: [changes, go-layout-lint-shard]` and `if: always() && needs.changes.outputs.code == 'true'`. It fails unless `needs.go-layout-lint-shard.result == 'success'`.
- [x] YAML validation command passes.
- [x] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 4. Deviations

- Step 1 says to add the aggregator "immediately after `go-layout-lint-shard:`". Inserting a job between a job key and its body would break the YAML. I placed the aggregator directly before `shellcheck:`, after the full shard job. This matches the brief's stated intent and the `go` / `go-test` pattern.
- Two commits instead of one: `2183 step 1` (rename) and `2183 step 1 aggregator` (new job).

Done: steps 1 to 2. Left: none.

## 5. Questions

- None.

## 6. Owner steps left

1. Merge the PR on green with `scripts/merge-pr-on-green.sh`. Then confirm the PR CI run shows a green `go-layout-lint` check next to the three `go-layout-lint-shard (...)` checks.
2. Confirm the automatic `Deploy staging` workflow succeeds on `main` after the merge.
