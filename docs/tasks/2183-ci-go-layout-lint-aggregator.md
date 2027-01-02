# 2183: Fix CI `go-layout-lint` aggregator check so staging/prod deploys pass

Status: todo
Depends on: none | Base commit: ce0437133 | Branch: task/2183-ci-go-layout-lint-aggregator
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Unblock automatic staging and production deployments by adding a `go-layout-lint` aggregator job in `.github/workflows/ci.yml` (mirroring the existing `go-test` + `go` pattern). After brief `2178` sharded `go-layout-lint` into 3 matrix jobs (`pages`, `guide`, `ultra`), GitHub no longer emits a check run literally named `go-layout-lint`, causing `.github/workflows/deploy-lightsail.yml` (line 116) to refuse deployment with `not green: go-layout-lint`.

## 2. Context

- Failing staging run `52955367301` on `ce0437133`: all 3 layout-lint matrix shards passed in CI (`52954642301`), yet `deploy-lightsail.yml` failed in 5 s because its `need` list checks for exact check-run name `"go-layout-lint"`.
- Existing aggregator pattern in `.github/workflows/ci.yml` lines 145-171:
  ```yaml
    go:
      runs-on: ubuntu-latest
      needs: [changes, go-test]
      if: always() && needs.changes.outputs.code == 'true'
      timeout-minutes: 5
      steps:
        - name: Check all Go test shards passed
          env:
            GO_TEST_RESULT: ${{ needs.go-test.result }}
          run: |
            if [ "${GO_TEST_RESULT}" != "success" ]; then
              echo "go-test shards failed (${GO_TEST_RESULT})" >&2
              exit 1
            fi

    go-layout-lint:
      runs-on: ubuntu-latest
      needs: changes
      if: needs.changes.outputs.code == 'true'
      timeout-minutes: 20
      strategy:
        fail-fast: false
        matrix:
          include:
            - { shard: pages, test_file: tests/test_go_pages_layout_lint_browser.py }
            - { shard: guide, test_file: tests/test_phase3_guide_layout_browser.py }
            - { shard: ultra, test_file: tests/test_ultra_pages_layout_lint_browser.py }
  ```
- `.github/workflows/deploy-lightsail.yml` line 116 checks:
  ```python
  need=["go","go-layout-lint","shellcheck","docker","secrets","caddy","context"]
  ```
  Adding a `go-layout-lint` aggregator job in `ci.yml` satisfies `deploy-lightsail.yml` (and any future branch-protection or merge script expecting `go-layout-lint`) without changing deploy logic.

## 3. Files

| Path | Action | What |
|---|---|---|
| `.github/workflows/ci.yml` | edit | Rename matrix job `go-layout-lint:` to `go-layout-lint-shard:` and add a `go-layout-lint:` aggregator job depending on `[changes, go-layout-lint-shard]` |

No other file may change.

## 4. Steps

1. Edit `.github/workflows/ci.yml`:
   - Rename the matrix job key at line 160 from `go-layout-lint:` to `go-layout-lint-shard:` (keep all steps, `needs: changes`, `if: needs.changes.outputs.code == 'true'`, matrix entries, and artifact names `go-layout-lint-shots-${{ matrix.shard }}` unchanged).
   - Immediately after `go-layout-lint-shard:` (before `shellcheck:`), add the aggregator job:
     ```yaml
       go-layout-lint:
         runs-on: ubuntu-latest
         needs: [changes, go-layout-lint-shard]
         if: always() && needs.changes.outputs.code == 'true'
         timeout-minutes: 5
         steps:
           - name: Check all Go layout-lint shards passed
             env:
               LINT_RESULT: ${{ needs.go-layout-lint-shard.result }}
             run: |
               if [ "${LINT_RESULT}" != "success" ]; then
                 echo "go-layout-lint shards failed (${LINT_RESULT})" >&2
                 exit 1
               fi
     ```
2. Validate `.github/workflows/ci.yml` parses cleanly as YAML and run `python3 scripts/context_lint.py`.
3. Commit cleanly on `task/2183-ci-go-layout-lint-aggregator`.

## 5. Do not touch

- `.github/workflows/deploy-lightsail.yml`
- `go/` or `tests/`

## 6. Commands

```bash
python3 -c 'import yaml; d=yaml.safe_load(open(".github/workflows/ci.yml")); jobs=d["jobs"]; assert "go-layout-lint-shard" in jobs and "go-layout-lint" in jobs; assert jobs["go-layout-lint"]["needs"]==["changes","go-layout-lint-shard"]; print("OK:", list(jobs.keys()))' 2>&1 | tail -30
```
Expected: `OK: [...]` containing both `go-layout-lint-shard` and `go-layout-lint`.

```bash
python3 scripts/context_lint.py 2>&1 | tail -30
```
Expected: `context lint: OK`.

## 7. Acceptance

- [ ] Matrix job renamed to `go-layout-lint-shard` with all 3 shards (`pages`, `guide`, `ultra`) intact.
- [ ] Aggregator job named `go-layout-lint` added with `needs: [changes, go-layout-lint-shard]` and `if: always() && needs.changes.outputs.code == 'true'`, failing non-zero unless `needs.go-layout-lint-shard.result == 'success'`.
- [ ] YAML validation command in §6 passes.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop, and write the report, if:

- an excerpt is not found;
- `PyYAML` is missing (use `python3 -c` or inspect indentation carefully and report if no YAML parser is installed);
- you reach 25 tool calls or about 50k tokens (write the report as `blocked`);
- a file outside §3 needs a change;
- §5 would be touched;
- a step is unclear;
- you need push, merge, secrets, SSH or deploy (hand that to the owner with the exact command).

## 9. Report

Write `docs/tasks/2183-report.md` (600 tokens at most) and set `Status: review`. The report has:

1. The files changed (`git diff --stat`).
2. Each command, with the last 5 lines of its output.
3. §7 ticked.
4. Deviations.
5. Questions.
6. Owner steps left.

## Risk list (for the reviewer)

- `.github/workflows/ci.yml`

## Owner steps

1. Merge PR on green via `scripts/merge-pr-on-green.sh` and confirm the PR CI run emits a green `go-layout-lint` check alongside the 3 `go-layout-lint-shard (...)` checks.
2. Confirm the automatic `Deploy staging` workflow succeeds on `main` after merge.
