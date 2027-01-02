# 2184 report

Status: review

## 1. Files changed

```
 README.md          | 103 ++++++++++++++++++-----------------------------------
 docs/OPERATIONS.md |  49 +++++++++++++++----------
 2 files changed, 65 insertions(+), 87 deletions(-)
```

Commits: `2184 step 1` (README), `2184 step 2` (OPERATIONS). This report is the third commit.

## 2. Commands (last 5 lines of output)

Step 1 check: `rg -n 'No Go code exists|cd App &&|App/app/db\.py|FastAPI' README.md`

```
no matches (rg exit 1)
```

Step 2 check: `rg -n 'Post-restore UbyPort|add-only|rollback-prod\.sh' docs/OPERATIONS.md`

```
666:  off-host copy of `/opt/ubyhost/deploy/lightsail/.env`. `scripts/rollback-prod.sh`
671:- **Post-restore UbyPort reconciliation.** Restoring a Postgres dump taken before
```

`python3 scripts/context_lint.py`

```
WARN  scripts/e2e/seed_parity_guest.py is named by open briefs ...
WARN  test_0705_v2_shell_browser.py::test_non_v2_dashboard_still_loads_the_old_stylesheets_and_sidebar is named by open briefs ...
WARN  test_signed_in_chrome.py::test_the_support_line_is_not_part_of_the_legal_link_row is named by open briefs ...
next free: task 2187 | goose migration 00055
context lint: OK
```

## 3. Acceptance (§7)

- [ ] `README.md` has zero Python/SQLite/Render/`App/` instructions. The §6 check passes, but the License and contact section still names `App/LICENSES/`, `render.yaml` and `App/app/config.py:276`. That section is not in §3, so I left it (see Questions).
- [x] `docs/OPERATIONS.md` `## Schema migrations` documents `migrations_pg/`, the Goose apply timing and the add-only rule.
- [x] `docs/OPERATIONS.md` documents image and `.env` pinning, and post-restore UbyPort reconciliation.
- [x] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 4. Deviations

- Done: steps 1 to 2 (README, OPERATIONS). All §6 commands run.
- README architecture names the binary `ubyhost-web` (from `go/cmd/ubyhost-web`) and says it runs as the `ubyhost-go` Compose service. The brief said `ubyhost-go`. `deploy.sh` calls the service `ubyhost-go`, so the OPERATIONS text keeps `ubyhost-go migrate apply`.
- Dropped the brief's WAL-G claim from the architecture paragraph. No WAL-G reference was found. The repo's OPERATIONS doc describes pg_dump plus Drive and S3 copies, and I followed that.
- Repository layout omits the top-level `generated_images/` directory, which is not in the brief's list.
- Tech stack table: kept only rows I could source (Go 1.26, PostgreSQL 17, Goose, Caddy, monitoring, backups). Removed the Python-era rows.
- Verified the image tag format in `.github/workflows/deploy-lightsail.yml` (`<ghcr repo>-go:<sha>`), so the brief's `-go` name is correct.

## 5. Questions

- The License and contact section of `README.md` still names `App/LICENSES/`, `render.yaml` and `App/app/config.py:276`. These are stale pointers to deleted code. Should they be cleaned in a follow-up, or is the section out of scope for Wave 0?

## 6. Owner steps left

1. Review the PR diff for `README.md` and `docs/OPERATIONS.md`, then merge on green with `scripts/merge-pr-on-green.sh`.
