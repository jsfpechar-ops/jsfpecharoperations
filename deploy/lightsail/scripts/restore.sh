#!/usr/bin/env bash
# SQLite restore was retired with the PostgreSQL cutover (plan sqlite-retirement S11).
# Use ./scripts/pg-restore.sh with AGE_IDENTITY_FILE instead.
set -euo pipefail

echo "UbyHost runs on PostgreSQL only; SQLite restore has been retired." >&2
echo "Use: AGE_IDENTITY_FILE=/root/ubyhost-backup.agekey ./scripts/pg-restore.sh <stamp>" >&2
exit 2
