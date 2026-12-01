# AWS Lightsail deployment (Docker)

**Production** for UbyHost runs here (e.g. **ubyhost.com**). Use **Render
`ubyhost-staging`** only for mock staging — see [DEPLOYMENT.md](DEPLOYMENT.md).

Lightsail gives you Docker Compose, HTTPS (Caddy), and a persistent SQLite volume
on a Frankfurt VM.

## Production instance (ubyhost.com)

**1782 final cutover:** `ubyhost` and `worker` leave compose; keep the last `ubyhost:local` image tag on the server 30 days for rollback.


Live production (October 2026) runs on a **General purpose** bundle. It replaced the
previous **Micro (1 GB RAM)** host, which was **decommissioned in October 2026**
after cutover to a new instance created from a snapshot (`Ubuntu-2`).

| | |
|--|--|
| **RAM** | 8 GB |
| **vCPUs** | 2 |
| **Disk** | 160 GB SSD |
| **Transfer** | 5 TB/month |
| **Region** | Frankfurt (`eu-central-1`, zone **a**) |
| **Lightsail bundle** | **$44 USD/month** (instance only; confirm in the console; static IP included in Lightsail pricing) |
| **Instance snapshots** | Billed **separately** from the bundle (automatic daily snapshots are enabled in production) |

Upgrades that create a **new** instance from a **snapshot** keep the disk (including
the Docker volume `ubyhost-data`). Reattach the **same static IP**, update GitHub
`LIGHTSAIL_KNOWN_HOSTS` if SSH host keys changed, and smoke-test — DNS stays
unchanged when the IP is reused.

## Recommended Lightsail plan

| Your scale | Bundle | Price (IPv4, approx.) | RAM |
|------------|--------|------------------------|-----|
| **Production (ubyhost.com)** | **General purpose 8 GB** | **$44/mo** (bundle only) | **8 GB** — see [Sizing](#sizing-wp32) |
| Solo host / cost-conscious try-out | Micro | ~$7/mo | 1 GB |
| Growing toward many properties on a budget | Small | ~$12/mo | 2 GB |
| **Not supported** | Nano | ~$5/mo | 512 MB — the app container has `mem_limit: 768m` |

Use **Frankfurt (`eu-central-1`)** or your nearest EU region. Enable the **static
IP** (included). Do **not** buy Lightsail managed MySQL — UbyHost uses SQLite on
disk.

**Recommended domain setup:** register on **Cloudflare** (or point `.cz`
nameservers there) and follow **[CLOUDFLARE.md](CLOUDFLARE.md)** for proxied DNS,
origin TLS, and `CLOUDFLARE_PROXY=1` in `.env`.

## Architecture

```
Internet → :443 Caddy (auto TLS) → ubyhost-go:8081 (Go web; Python web and worker retired per brief 1782)
                                      ↓
                              volume: ubyhost-data
                              (ubyhost.db, photos, backups)
```

Optional `ubyhost-go` (Go port, G1b, profile `go`) serves no traffic until a Caddy route exists (G2). Its data volume is mounted writable (decision 2026-11-14): the Go routes that add a guide photo or delete passport photo files need it; after changing the mount run "docker compose --profile go up -d ubyhost-go".

Owner step: add `go` to `COMPOSE_PROFILES` in `.env` (for example `COMPOSE_PROFILES=go`, or append `,go`), then deploy. It serves nothing until G2.

## One-time setup

### 1. Create the instance

1. [Lightsail](https://lightsail.aws.amazon.com/) → **Create instance**
2. **Linux / Ubuntu 24.04**
3. **General purpose 8 GB** for production-scale hosting, or **Micro** (1 GB) /
   **Small** (2 GB) for a minimal try-out
4. Attach a **static IP**
5. Open firewall: **HTTP 80**, **HTTPS 443**, **SSH**

### 2. Point DNS

Create a **proxied** A record in Cloudflare → static IP (see
**[CLOUDFLARE.md](CLOUDFLARE.md)**). Wait for DNS to propagate before the first
deploy.

### 3. Bootstrap the server

SSH in, then:

```bash
sudo bash deploy/lightsail/scripts/setup-server.sh
```

Or clone first:

```bash
sudo apt-get update && sudo apt-get install -y git
sudo git clone https://github.com/jsfpechar-ops/jsfpecharoperations.git /opt/ubyhost
cd /opt/ubyhost
sudo bash deploy/lightsail/scripts/setup-server.sh
```

Log out and back in so Docker group membership applies (if using `ubuntu` user).

### 4. Configure environment

```bash
cd /opt/ubyhost/deploy/lightsail
cp .env.example .env
nano .env
```

Required in `.env`:

| Variable | Example |
|----------|---------|
| `UBYHOST_DOMAIN` | `ubyhost.yourdomain.cz` |
| `ACME_EMAIL` | `you@yourdomain.cz` |
| `UBYHOST_PUBLIC_BASE_URL` | `https://ubyhost.yourdomain.cz` |
| `UBYHOST_ADMIN_EMAIL` | `you@yourdomain.cz` |
| `UBYHOST_UBYPORT_ENV` | `test` (then `prod` after validation) |

`deploy.sh` generates `UBYHOST_SECRET_KEY` automatically if left empty.

### 5. Deploy

```bash
chmod +x scripts/*.sh
./scripts/deploy.sh
```

Verify:

```bash
./scripts/status.sh
curl -sS "https://YOUR_DOMAIN/healthz"
```

Sign in, complete the [production checklist](PRODUCTION_CHECKLIST.md), and enter
UbyPort credentials per property.

## Environment variables (what breaks if wrong)

Filled from `deploy/lightsail/.env.example`. `deploy.sh` runs `scripts/preflight.sh`
before the image build.

| Variable | Required | If missing / wrong |
|----------|----------|--------------------|
| `UBYHOST_DOMAIN` | yes | Caddy TLS host wrong; preflight fails |
| `ACME_EMAIL` | yes | Let's Encrypt contact / Caddy env empty |
| `UBYHOST_PUBLIC_BASE_URL` | yes | Guest permalinks and cookies point at the wrong origin |
| `UBYHOST_ADMIN_EMAIL` | yes (first boot) | The first administrator falls back to `UBYHOST_OPERATOR_EMAIL`; the first login link is in `/data/initial_admin_login` |
| `UBYHOST_DEPLOYMENT` | yes (`production`) | Settings / logs show the wrong tier; `prod` UbyPort is refused unless this is `production` |
| `UBYHOST_UBYPORT_ENV` | yes (`test` then `prod`) | `mock` reports nowhere; `prod` on Render or without `production` **refuses to start** |
| `UBYHOST_SECRET_KEY` | auto-generated if empty | Must be ≥32 chars. **Losing it** invalidates sessions and encrypted UBY-WS passwords |
| `CLOUDFLARE_PROXY` | `1` on ubyhost.com | `1` without origin certs → deploy abort; `0` uses Let's Encrypt (needs grey-cloud DNS) |
| `UBYHOST_GUEST_PIN` | `1` | `0` on production: preflight **warns**; permalinks are open to anyone with the URL |
| `UBYHOST_ENABLE_SCHEDULER` | `1` | `0`: no iCal poll, no auto-submit sweep, no deadline watch, no 12h photo purge |
| `TURNSTILE_SECRET` | production login | Host login bot check disabled if empty |
| `UBYHOST_ICAL_ALLOW_PRIVATE` | must stay unset/`0` | Preflight **fails** on production (SSRF) |

`UBYHOST_DATA_DIR` is forced to `/data` by Compose. Do not point it at the git tree.

## Data on the Docker volume `ubyhost-data`

Mounted at `/data` inside `ubyhost` (uid **10001**):

| Path | What |
|------|------|
| `/data/ubyhost.db` | SQLite (stays, guests, submissions, encrypted WS passwords) |
| `/data/ubyhost.db-wal` / `-shm` | WAL files while the app is running — use `sqlite3 .backup`, not a raw `cp` of a live DB |
| `/data/secret_key` | Fallback signing/encryption key if env `UBYHOST_SECRET_KEY` is empty |
| `/data/initial_admin_credentials` | One-time bootstrap password if env password was empty |
| `/data/passport_photos/` | Temporary ID uploads (not included in `backup_data.sh`; they expire after verification / sweep) |
| `/data/backups/<stamp>/` | Snapshots are age-encrypted (`ubyhost-backup.tar.age`) with time-based retention; see `deploy/lightsail/README.md` |

Volume is **not** replaced on `./scripts/deploy.sh`. Code updates only.

## Deploy path and failure modes

```
GitHub Actions (optional)
  workflow Deploy production
    → SSH ubuntu@LIGHTSAIL_HOST
    → git fetch + git reset --hard origin/main
    → cd deploy/lightsail && ./scripts/deploy.sh
         → preflight.sh
         → docker compose build --pull
         → docker compose up -d
         → internal /healthz
         → smoke-remote.sh (public; warnings only if DNS/TLS fail)
Caddy :443 → ubyhost-go:8081
```

| Failure | What you see | Fix |
|---------|--------------|-----|
| No git at `/opt/ubyhost` | CI bootstraps if the lightsail layout exists; otherwise aborts | Clone as in setup, or let CI bootstrap |
| Wrong branch / stale tree | `git reset --hard origin/main` **discards local edits** | Keep `.env` and `caddy/certs/` outside git (already gitignored) |
| Stale image | Compose builds `ubyhost:local` each deploy with `--pull` of base images | If a layer looks cached wrongly: `docker compose build --no-cache` |
| Automatic deploy after every green CI | On: every green CI run on `main` deploys (so merging deploys) | Hold a PR as draft until it may go live; re-run by hand: Actions → Deploy production → Run workflow, type DEPLOY |
| App starts but public HTTPS fails | Internal healthz OK; `smoke-remote.sh` warns | Cloudflare Full (strict), origin certs, Lightsail :443 |

Rollback **code** (data stays):

```bash
cd /opt/ubyhost
git fetch origin main
git reset --hard <known-good-sha>
cd deploy/lightsail && ./scripts/deploy.sh
```

Rollback **to an earlier deployed commit** by its image (no build; only commits that were deployed from GitHub have images). One command on the server, with `SHA` the full 40-character commit and `REPO` the lowercase `owner/repo`:

```bash
cd /opt/ubyhost && SHA=<full-sha> REPO=<owner/repo> && git fetch origin "$SHA" && git reset --hard "$SHA" && cd deploy/lightsail && UBYHOST_IMAGE="ghcr.io/$REPO:$SHA" UBYHOST_GO_IMAGE="ghcr.io/$REPO-go:$SHA" ./scripts/deploy.sh
```

The quicker undo of the last deploy is the automatic one: `deploy.sh` restores `ubyhost:previous` and `ubyhost-go:previous` by itself when a deploy fails its checks.

**Go-only deploy downtime (brief 1782):** `deploy.sh` applies goose migrations, then runs `compose up` for Caddy and Postgres **without** `--remove-orphans` so any stopped Python containers keep serving until the new Go slot passes its health wait (about 5–60 seconds on a quiet host). Only then does it run `compose up --remove-orphans`, retire `ubyhost`/`worker`, and reload Caddy. Expect a short window where only the Go route set answers; there is no Python fallback in the Caddyfile after this release. Deploy in a quiet hour.

**Rollback after migration 00024:** the column `guide_import.codes_left_out` makes older app images refuse to start. Automatic `deploy.sh` rollback drops that column before it restores `:previous` images. For a manual rollback use `./scripts/rollback-prod.sh` (dry-run by default) or `ROLLBACK_CONFIRM=yes ./scripts/rollback-prod.sh` from the repo root on the server. Leaving `apartment_entry_code` and widened CHECK constraints is safe for older code.

**Rollback target files (brief 2044):** a successful deploy writes the new HEAD to `deploy/lightsail/.deployed-sha` and moves the previous `.deployed-sha` to `.previous-deployed-sha` (gitignored). While `.deploy-in-progress` exists, a deploy did not finish — do not re-run deploy blindly. After a **successful** deploy, `rollback-prod.sh` prefers `.previous-deployed-sha` over `.deployed-sha` so the restored `docker-compose.yml` and Caddyfile match the `:previous` images, not the current git checkout.


Rollback **UbyPort target** (test ↔ prod): edit `.env` `UBYHOST_UBYPORT_ENV`, then `./scripts/deploy.sh`.

### Schema apply: Python or Go (`UBYHOST_SCHEMA_APPLY`)

On PostgreSQL, `deploy.sh` applies pending goose files (`App/migrations_pg/`) with the new image before `up`; a failure stops the deploy and the running stack stays as it was. `.env` `UBYHOST_SCHEMA_APPLY` picks the code that does it:

| Value | What runs |
|---|---|
| unset, empty or `python` (default) | `scripts/pg_schema.py apply --expect-database ubyhost` in the new `ubyhost` image |
| `go` | The Go image is built first (a GitHub deploy that pulled the CI-built Go image uses that one and builds nothing), then `docker compose --profile go run --rm --no-deps -T ubyhost-go migrate apply --expect-database ubyhost` (works whether or not `COMPOSE_PROFILES` has `go`) |
| anything else | `deploy.sh` stops before touching the stack; `go` on SQLite stops too |

The Go command (`ubyhost-web migrate plan|check|apply --expect-database <db>`) makes the same checks as Python: the public schema, the database name, and the authority marker in `/data/database-authority.json` (database, schema and URL fingerprint). It takes the same advisory locks, runs every pending goose file in one transaction and commits only when the schema then matches what the app expects. It applies goose files only: a fresh, empty database still needs `pg_schema.py apply` (or `pg-cutover.sh`) once, and Go refuses with "legacy schema not set up". `pg-cutover.sh` stays Python-only: it copies SQLite data, and Go has no SQLite.

Writing a goose twin: production so far ran each twin after its SQLite migration (where it is a no-op); Go runs the twin alone. Both `check` commands compare column names, types and NOT NULL, index names, triggers and functions only. `App/tests/test_go_schema_migrate.py` (CI job `test-postgres-full`) also compares defaults, constraints and index definitions of a Go-applied database with a Python-built one, so write `DEFAULT`, `CHECK`, `UNIQUE` and `REFERENCES ... DEFERRABLE INITIALLY IMMEDIATE` exactly as the translated SQLite file has them. No test sees a data backfill (the test databases are empty): copy every `INSERT`/`UPDATE` of the SQLite file into the twin and check it by reading.

Rollback: remove `UBYHOST_SCHEMA_APPLY` from `.env` (or set it to `python`), then `./scripts/deploy.sh`. Both write the same `goose_db_version` rows, so Python can always take over from Go. Go can take over from Python as long as the functions and triggers Python re-creates on every apply (`ubyhost_sqlite_date` and the six invoice guards in `App/app/db_postgres.py`) match what the app expects; when a PR changes one of them, Go `check` and `apply` fail closed with "Python-owned DDL" and the deploy stops before `up`. Then deploy once with `UBYHOST_SCHEMA_APPLY=python`, and switch back to `go` after it.

## Day-to-day commands

All from `deploy/lightsail/`:

| Command | Purpose |
|---------|---------|
| `./scripts/preflight.sh` | Validate `.env` without building |
| `./scripts/deploy.sh` | Rebuild image and restart after `git pull` |
| `./scripts/status.sh` | Containers, **internal** env (`deployment` / `ubyport_env`), public healthz, `df` |
| `./scripts/smoke-remote.sh` | Curl `/healthz`, `/login`, `/legal`, `/privacy` |
| `./scripts/logs.sh` | Tail all logs |
| `./scripts/logs.sh ubyhost` | App logs only |
| `./scripts/backup.sh` | Age-encrypted snapshot with time-based retention |
| `./scripts/restore.sh <stamp>` | Stop app, replace DB from a volume snapshot, start, wait for health |
| `AGE_IDENTITY_FILE=… ./scripts/pg-restore.sh <stamp>` or `… ./scripts/pg-restore.sh --file /path/to/ubyhost-pg.dump.age` | Stop app and worker, restore the age-encrypted PostgreSQL dump from a snapshot or from a local `.age` file on the host (for example from Drive), start (refuses while on SQLite). `--file` means a rebuilt box: it writes `.restored-box` and refuses while scheduled filing is on ([DISASTER_RECOVERY](DISASTER_RECOVERY.md), "Two servers never file at once"). On the live box use the `<stamp>` form; if you must use `--file` there, prefix `UBYHOST_FILING_GUARD_OVERRIDE=1` on that one command (never `export` it), then run `rm .restored-box` |
| `./scripts/pg-cutover.sh rehearse` | Copy the SQLite data into a throwaway PostgreSQL database, verify it, drop it |
| `./scripts/pg-cutover.sh cutover` | Stop the app, copy and verify into PostgreSQL, switch `.env`, start; any failure returns to SQLite |
| `./scripts/pg-cutover.sh rollback` | Switch `.env` back to SQLite (type ROLLBACK to confirm) |
| `./scripts/backup-gdrive.sh` | rclone copy of today's snapshot folder (made by `backup.sh`) to Google Drive |
| `docker compose run --rm --no-deps ubyhost python scripts/pg_schema.py apply --expect-database ubyhost` | Apply pending PostgreSQL goose migrations (`App/migrations_pg/`) after a deploy whose notes mention a goose file; the app will not start while one is pending |
| `./scripts/pg-app-role.sh apply` or `check` | Create or refresh the restricted app role `ubyhost_app` and its object ownership (owner step, once; again after a restore or cutover) |
| `docker compose --profile go run --rm --no-deps ubyhost-go migrate check --expect-database ubyhost` | Go check of the PostgreSQL schema (`plan` lists pending goose files, `apply` applies them); see [Schema apply](#schema-apply-python-or-go-ubyhost_schema_apply) |

Public `GET /healthz` in **production** returns `status`, `version`, `data_dir_writable` only (no env labels). Confirm `ubyport_env` with `./scripts/status.sh` or Settings.

**Schema changes are goose files only (brief 1470).** `App/app/migrations/` (SQLite 0002-0045) is frozen: `App/tests/test_sqlite_migrations_frozen.py` fails any PR that adds, edits, renames or deletes a file there. A new schema change is one goose file in `App/migrations_pg/` (number = highest + 1), applied with the `pg_schema.py apply` row above. It has no SQLite twin, so the Python tests that run on SQLite do not see it; the existing twins stay as they are. Why, and the steps that follow: [plan](plans/sqlite-retirement.md).

### Automatic backups

Daily on-volume snapshot (03:00 UTC):

```bash
(crontab -l 2>/dev/null; echo "0 3 * * * cd /opt/ubyhost/deploy/lightsail && ./scripts/backup.sh >> /var/log/ubyhost-backup.log 2>&1") | crontab -
```

Daily off-site to Google Drive (04:00 UTC, after the 03:00 local backup) after `rclone config` remote **`gdrive`**. `backup-gdrive.sh` takes no snapshot of its own: it uploads today's folder from `backup.sh` and fails if there is none:

```bash
(crontab -l 2>/dev/null; echo "0 4 * * * cd /opt/ubyhost/deploy/lightsail && ./scripts/backup-gdrive.sh >> /var/log/ubyhost-gdrive.log 2>&1") | crontab -
```

Daily off-site to S3 (03:30 UTC, after the 03:00 local backup) after `rclone config` remote **`s3`**. `backup-s3.sh` first runs `backup.sh` itself (a fresh snapshot), so a failed backup also stops the upload:

```bash
(crontab -l 2>/dev/null; echo "30 3 * * * cd /opt/ubyhost/deploy/lightsail && UBYHOST_S3_BUCKET=your-bucket-name ./scripts/backup-s3.sh >> /var/log/ubyhost-s3.log 2>&1") | crontab -
```

`backup-s3.sh` never deletes old copies: an S3 lifecycle rule on the `UbyHost-backups/` prefix expires them after 30 days (the off-site window in `docs/privacy/RETENTION.md`). Check a run with `tail -30 /var/log/ubyhost-s3.log`; a good run ends with `Uploaded to`.

In production `backup.sh` exits 1 and sends no ping when no PostgreSQL dump can be taken: with postgres stopped it takes and prunes no snapshot; with `UBYHOST_DATABASE_URL` unset it keeps the snapshot but still fails. A failed pre-deploy backup stops `deploy.sh`. Dead-man ping: `UBYHOST_BACKUP_PING_URL` in `.env` holds the ping URL of a healthchecks.io check (period 1 day, grace 2 hours); `backup.sh` calls it only after a complete backup, so a missed or failed night raises an alert.

`backup.sh` runs `sqlite3 … '.backup'` **inside the running container**, so a concurrent write is snapshotted consistently (SQLite hot backup). A raw `cp ubyhost.db` while the app is up can capture a torn file — do not do that.

**PostgreSQL:** the nightly dump (`ubyhost-pg.dump.age`) is written into the same daily snapshot folder, so the S3/Drive copies and the Lightsail snapshots cover it.

**Retention:** snapshots are age-encrypted (`ubyhost-backup.tar.age`) with time-based retention; see `deploy/lightsail/README.md`. Older points exist only if you copied them off-site (Drive/S3) **before** they aged out. `backup-gdrive.sh` deletes Drive copies older than 30 days; the S3 lifecycle rule expires S3 copies after 30 days.

Passport photos are **not** in the DB backup. After restore, unverified uploads may be missing; hosts re-check IDs if needed.

**Backup layers (0421).** One continuous copy, one quick local copy and one independent copy are enough:

| Layer | How often | Kept | Used for |
|---|---|---|---|
| `backup.sh` pg_dump on the S3 copy | daily (brief 1020) | see `backup-s3.sh` | off-site copy; Litestream was retired on 2026-11-07 |
| `backup.sh` on the volume | daily 03:00 UTC | `UBYHOST_BACKUP_RETENTION_DAYS` (set `7` in production `.env`) | quick restore on the same server |
| `backup-s3.sh` | daily 03:30 UTC | 30 days (bucket lifecycle rule) | main off-site copy, including a new instance |
| `backup-gdrive.sh` | daily 04:00 UTC | 30 days | second copy outside AWS |
| Lightsail automatic snapshots | daily | 7 | keep on: the only copy of the whole server (`.env`, origin certs, cron, photos) and the fastest full restore; billed per GB, so a 7-day local retention keeps them small |

WAL-G point-in-time recovery (production only, after the rollout in [OPERATIONS](OPERATIONS.md#wal-g-continuous-archiving-and-point-in-time-recovery)): daily base backup 04:30 UTC and a check every 10 minutes. Create the log files first, or cron silently skips both commands: `sudo touch /var/log/ubyhost-walg-backup.log /var/log/ubyhost-walg-check.log && sudo chown ubuntu:ubuntu /var/log/ubyhost-walg-backup.log /var/log/ubyhost-walg-check.log`.

```bash
(crontab -l 2>/dev/null; echo "30 4 * * * cd /opt/ubyhost/deploy/lightsail && ./scripts/walg-backup.sh >> /var/log/ubyhost-walg-backup.log 2>&1") | crontab -
(crontab -l 2>/dev/null; echo "*/10 * * * * cd /opt/ubyhost/deploy/lightsail && ./scripts/walg-check.sh >> /var/log/ubyhost-walg-check.log 2>&1") | crontab -
```

## Restore runbook (same instance)

The age identity stays on the host, never on the volume. Backup scripts pick the running app slot through `scripts/lib-docker.sh` (`ubyhost_app_service`, `ubyhost_app_exec`); do not hard-code `docker compose exec ubyhost` on Go-only production.

**PostgreSQL (production):**

1. List stamps (from `deploy/lightsail/`): `. scripts/lib-docker.sh && ubyhost_app_exec sh -c 'ls -1 /data/backups 2>/dev/null | sort -r'`
2. `AGE_IDENTITY_FILE=/path/on/host ./scripts/pg-restore.sh <stamp>` (or `./scripts/pg-restore.sh --file /path/to/ubyhost-pg.dump.age`).
3. Sign in. Open **one stay** and **Reports** — confirm guests and a known Doručenka still exist.
4. If login fails after restore, `UBYHOST_SECRET_KEY` in `.env` does not match the key in force when the dump was taken. Set `.env` to that key, then `./scripts/deploy.sh`.

**SQLite (legacy / rollback):** `./scripts/restore.sh` with no stamp lists stamps interactively; with a stamp it restores `ubyhost.db` from the age snapshot and waits for `/healthz`.

### Restore onto a **new** Lightsail instance

1. Create instance, static IP, firewall 22/80/443. Run `setup-server.sh`. Clone repo to `/opt/ubyhost`.
2. Copy `.env` (do not commit it) and `caddy/certs/origin*.pem` from the old host or a secrets store. **Before the first deploy**, set `UBYHOST_SECRET_KEY` in `.env` to the production key from the password manager: with it empty, `deploy.sh` generates a new key and the restored guest data and UBY-WS passwords cannot be decrypted.
3. `./scripts/deploy.sh` once so volume `ubyhost-data` exists.
4. `docker compose stop ubyhost`
5. Restore the database from the newest dump (S3 or Drive copy): run `./scripts/pg-restore.sh <stamp>` as in the backup section. **For an old SQLite snapshot instead:** place `ubyhost.db` and `secret_key` on the host and run:

```bash
docker run --rm -v ubyhost-data:/data -v "$PWD/restore-in":/backup alpine \
  sh -c 'cp /backup/ubyhost.db /data/ubyhost.db
         cp /backup/secret_key /data/secret_key
         chown 10001:10001 /data/ubyhost.db /data/secret_key
         chmod 600 /data/ubyhost.db /data/secret_key'
```

6. If `UBYHOST_SECRET_KEY` is empty and `/data/secret_key` exists, deploy.sh uses the file. Never replace the key on a server that already has data.
7. `./scripts/deploy.sh` then `./scripts/status.sh` and a login test.
8. Point Cloudflare A record at the **new** static IP. Keep Full (strict).

**Rebuild drill (once a quarter).** Run steps 1 to 7 on a throwaway instance, skip step 8, sign in through `curl --resolve` or a hosts-file entry, and note how long it took in [status](context/status.md). Delete the instance afterwards. The drill proves the dump, the `.env` copy and the password-manager key together.

## Scheduler

The cutover uses the Go scheduler: set `UBYHOST_SCHEDULER=go` and
`UBYHOST_ENABLE_SCHEDULER=1`. Keep `UBYHOST_GO_JOB_KINDS` and
`UBYHOST_JOB_QUEUE_KINDS` identical to the 14-kind active plan documented in
[ENVIRONMENT.md](ENVIRONMENT.md#scheduler). Set positive
`UBYHOST_ICAL_POLL_MINUTES` and `UBYHOST_SUBMIT_SWEEP_MINUTES`; Go refuses the
switch if either interval is zero or the job lists differ. The former Python
worker fallback and mixed-stack queue descriptions are historical. Payments
are retired, so `stripe_sweep` is not part of the active Go plan.

### Owner cutover checks

Before approving the cutover, verify these values in the private deployment
configuration. Do not paste environment values, heartbeat URLs, or credentials
into this runbook, a report, or a ticket.

1. Confirm `UBYHOST_SCHEDULER=go` and `UBYHOST_ENABLE_SCHEDULER=1`.
2. Confirm both job lists match the documented 14 active kinds exactly and
   `UBYHOST_PAYMENTS_RETIRED=1`; confirm `stripe_sweep` is absent.
3. Confirm the iCal and submission sweep intervals are positive.
4. For the first cutover week, explicitly set
   `UBYHOST_RETENTION_AUTOPURGE=0`. In production, setting it to `1` enables
   live purge even when `UBYHOST_GO_RETENTION_APPLY` is unset or `0`. The Go
   apply flag is additionally required for live purge outside production.
   Review the dry-run retention counts before restoring the intended policy.
5. Confirm the required heartbeat destinations are present in private config:
   `UBYHOST_HEARTBEAT_URL`, `UBYHOST_HEARTBEAT_ICAL_URL`, and
   `UBYHOST_HEARTBEAT_FILING_URL`. Record presence only, never the URL.
6. Record each check as confirmed or pending. If sharing retention evidence,
   include only aggregate counts with identifiers and row details removed.

The former Python worker's every-minute queue fallback, and the associated
mixed-stack rollback guidance, do not describe this Go-only cutover.

## Sizing (WP32)

Production: Lightsail **8 GB RAM, 2 vCPUs, 160 GB SSD**. Every value is set in
`.env`; the compose file holds the defaults.

| Setting | `.env` variable | Production (8 GB) | Staging (2 GB) |
|---------|-----------------|-------------------|----------------|
| Web workers (uvicorn) | `UBYHOST_WEB_WORKERS` | `4` (image default `2`) | `2` |
| Web `mem_limit` | `UBYHOST_WEB_MEM` | `2g` (default) | `896m` |
| Worker `mem_limit` | `UBYHOST_WORKER_MEM` | `1g` (default) | `448m` |

| Caddy `mem_limit` | `UBYHOST_CADDY_MEM` | `256m` (default) | `128m` |
| Local snapshots kept | `UBYHOST_BACKUP_RETENTION_DAYS` | `7` (default `30`) | `7` |

- Four workers on two vCPUs: requests mostly wait on SQLite, UbyPort or mail,
  so two per core keeps the CPUs busy. SQLite still has one writer at a time.
- The caps add up to 3.5 GB; the rest is for the OS, Docker and the page cache
  that serves SQLite reads. A cap is a ceiling, not a reservation.
- `mem_limit` applies only to running containers. It has no effect on
  `docker compose build` speed: the build runs in BuildKit outside these
  limits, and is bound by the CPUs, the disk and the network.
- After changing a value: `./scripts/deploy.sh` (or `docker compose up -d`),
  then `docker stats --no-stream` shows the new limits.

| Job | Interval |
|-----|----------|
| iCal sync | `UBYHOST_ICAL_POLL_MINUTES` (60) |
| UbyPort submit sweep | `UBYHOST_SUBMIT_SWEEP_MINUTES` (10) |
| Deadline alerts | 30 min |
| Guest e-mail (`mail`) | 5 min |
| Stale passport photo purge | 12 h |

If you deploy with the scheduler **off**, calendars and automatic sends freeze until you set `1` and redeploy. Manual **Submit** still works. CI/smoke sets the scheduler off on purpose.

## Disk, logs, photos

Production has **160 GB** root disk; smaller bundles have much less. Watch:

```bash
df -h
docker system df
docker compose exec ubyhost du -sh /data /data/passport_photos /data/backups
```

Photos grow until hosts verify IDs or the 30-day stale sweep runs. Snapshots are age-encrypted with time-based retention; see `deploy/lightsail/README.md`. Docker logs: `docker compose logs --since 24h ubyhost`. Install `/etc/logrotate.d/ubyhost` as printed by `setup-server.sh` for `/var/log/ubyhost-*.log`.

Every successful deploy runs `docker image prune -f` and `docker builder prune -f`, so old app images and build cache do not fill the disk. Never run `docker image prune -a` or `docker system prune`: they delete `ubyhost:previous` (the rollback image) and the pinned service images. If the disk is above 70% between deploys, run the two commands by hand and check `docker system df`. The compose file caps each container's log at 10 MB x 3 files.

**One-time: cap the system journal at 100 MB (owner, once per server).**
1. Log in to the server.
2. Run: `sudo mkdir -p /etc/systemd/journald.conf.d`
3. Run: `printf '[Journal]\nSystemMaxUse=100M\n' | sudo tee /etc/systemd/journald.conf.d/ubyhost.conf`
4. Run: `sudo systemctl restart systemd-journald`
5. Check: `journalctl --disk-usage` prints 100 MB or less (it may take a day to shrink).

Lightsail **snapshots** of the whole instance are a useful extra (not a substitute for `backup.sh` + Drive).

## Updating after code changes

```bash
cd /opt/ubyhost
git pull origin main
cd deploy/lightsail
./scripts/deploy.sh
```

The database volume is **not** replaced on deploy — only application code updates.

### Deploy from GitHub Actions

Production deploys automatically when CI on `main` finishes green, so every merge deploys. To re-run by hand: Actions → Deploy production → Run workflow, type DEPLOY.

Workflow **Deploy production** pins the run to the current `main` revision, verifies CI is green for it, builds the app image and the Go image on the GitHub runner, pushes both to GHCR (`ghcr.io/<owner>/<repo>:<commit sha>` and `...-go:<commit sha>`, plus a moving `production` or `staging` tag), then SSHs and runs `git reset --hard` + `./scripts/deploy.sh`. The server only pulls the two images; it does not build on a GitHub deploy (a manual `./scripts/deploy.sh` on the server still builds). If a pull fails, `deploy.sh` stops before changing anything and the old containers keep running. The images are public because the repo is public; GHCR creates each new package as private, so after the first push of a new package the owner sets it to public (Packages, the package, Package settings, Change visibility).

| Secret | Purpose |
|--------|---------|
| `LIGHTSAIL_HOST` | Static IP |
| `LIGHTSAIL_SSH_PRIVATE_KEY` | Ubuntu user key |

Without the host/key secrets, the job skips.

### No personal access token

The deploy uses no personal access token. The runner uses its own short-lived `GITHUB_TOKEN` (permissions `contents: read`, `checks: read`, `packages: write`) for the git fetch, the CI check and the GHCR push; git gets it as a request header, never in a URL. The server gets no token: the repo and the GHCR packages are public, so it runs `git fetch` and `docker pull` anonymously, `origin` stays `https://github.com/<owner>/<repo>.git`, and nothing is written to `/opt/ubyhost/.git/config` (the next deploy also overwrites a tokenised URL left by an older run). Before `git reset --hard` the deploy prints local drift from `git status --short`; it does not fail on it. The repo secret `GH_DEPLOY_TOKEN` is unused and can be deleted. In GitHub: Settings, Actions, General, Workflow permissions may stay on read-only (the workflow declares its own); each GHCR package (`<repo>` and `<repo>-go`) must be public.

## Migrating from Render

1. On Render: download `ubyhost.db` from the persistent disk (Shell or backup).
2. On Lightsail: deploy once so the volume exists.
3. Stop the stack: `docker compose down`
4. Copy the database into the volume:

   ```bash
   docker run --rm -v ubyhost-data:/data -v "$PWD":/backup alpine \
     sh -c 'cp /backup/ubyhost.db /data/ubyhost.db && chown 10001:10001 /data/ubyhost.db'
   ```

5. Copy `secret_key` from Render `data/` too if you have it (keeps encrypted
   UbyPort passwords working). Otherwise re-enter UbyPort logins per apartment.
6. `./scripts/deploy.sh`
7. Set the **same** `UBYHOST_SECRET_KEY` in `.env` as on Render if you copied
   `secret_key`.

## Go-live on UbyPort

Do **not** set `prod` until the test-submission report in [PRODUCTION_CHECKLIST.md](PRODUCTION_CHECKLIST.md) is signed.

1. `.env`: `UBYHOST_DEPLOYMENT=production`, `UBYHOST_UBYPORT_ENV=test`.
2. Complete one controlled stay on the **test** SOAP endpoint; archive Doručenka.
3. Change to `UBYHOST_UBYPORT_ENV=prod` and run `./scripts/deploy.sh`.
4. Settings must show the red **prod** badge. Submit one real guest batch.

If a wrong **prod** batch went out: do not spam retries. Download Doručenka, follow [error mapping](PRODUCTION_CHECKLIST.md#ubyport-errors-host-actions). Contact Foreign Police (`reguby@pcr.cz` / data box `ybndqw9`) only if the register holds incorrect personal data you cannot correct in-app. Roll the app back to `test` only to **stop further live sends**; that does not un-report what already succeeded.

## Scaling the instance

**Same instance, larger bundle:** Lightsail → **Change plan** → pick a bigger
bundle → reboot if prompted. The Docker volume survives.

**New instance from snapshot** (as in the October 2026 upgrade): create the larger
instance from a snapshot, attach the static IP, start the stack, update
`LIGHTSAIL_KNOWN_HOSTS` in GitHub, run **Deploy production** or `./scripts/deploy.sh`.

No application code changes are required for either path.

## Troubleshooting

| Symptom | Fix |
|---------|-----|
| **HTTPS hangs**; `curl http://YOUR_IP/healthz` returns **308** but `https://your-host/healthz` never connects | Open **HTTPS (443)** in the **Lightsail** instance **Networking → IPv4 firewall** (not only `ufw` on the VM). Keep **HTTP (80)** for Let's Encrypt. |
| Caddy / SSL errors | Cloudflare: Full (strict) + origin certs; or `CLOUDFLARE_PROXY=0` for Let's Encrypt |
| Need to know `ubyport_env` | Public `/healthz` omits it in production. Use `./scripts/status.sh` or Settings |
| `status.sh` shows `deployment=local` | Set `UBYHOST_DEPLOYMENT=production` in `.env`, redeploy |
| Out of memory | On small bundles, upgrade the plan; the app container is capped at `768m` in Compose — raising that is optional on 8 GB hosts. Or export PDFs in smaller date ranges |
| Guest links wrong host | `UBYHOST_PUBLIC_BASE_URL` must match your HTTPS domain exactly |
| Container exits immediately | `UBYHOST_UBYPORT_ENV=prod` on Render-like env or without `production` — read `./scripts/logs.sh ubyhost` |

## Cost summary

| Item | Monthly (approx.) |
|------|-------------------|
| **Production: General purpose 8 GB bundle** | **$44** |
| Automatic Lightsail instance snapshots | extra (not included in the $44 bundle) |
| Minimal try-out: Micro (1 GB) | ~$7 |
| Static IP | included with Lightsail instance |
| Managed database | **not needed** |

Production spend is the **$44** bundle plus snapshot storage. A solo operator on
Micro is **~$7** for the bundle plus any snapshots they enable. Compare with
Render Starter (~$7 + disk) for staging-only workloads — live UbyPort reporting
stays on Lightsail.
