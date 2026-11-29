#!/usr/bin/env bash
# Quick production health check.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

# shellcheck source=lib-docker.sh
source "$(dirname "$0")/lib-docker.sh"

if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091
  source .env
  set +a
fi

if compose_has_go_app; then
  docker compose --profile go ps
else
  docker compose ps
fi

echo ""
echo "Internal runtime (not exposed on public /healthz in production):"
if compose_has_go_app && ! compose_has_python_app; then
  if svc="$(ubyhost_app_service)"; then
    healthz="FAIL"
    if ubyhost_app_healthz_ok; then
      healthz="ok"
    fi
    echo "active_go_slot= ${svc}"
    echo "healthz= ${healthz}"
    echo "deployment= ${UBYHOST_DEPLOYMENT:-}"
    echo "ubyport_env= ${UBYHOST_UBYPORT_ENV:-}"
    echo "scheduler= ${UBYHOST_ENABLE_SCHEDULER:-}"
    echo "guest_pin= ${UBYHOST_GUEST_PIN:-}"
    echo "public_base_url= ${UBYHOST_PUBLIC_BASE_URL:-}"
  else
    echo "(ubyhost-go not running — start with ./scripts/deploy.sh)"
  fi

  echo ""
  echo "Background scheduler (Go in-process):"
  case "${UBYHOST_ENABLE_SCHEDULER:-1}" in
    0|false|FALSE|no|NO|off|OFF)
      echo "disabled (UBYHOST_ENABLE_SCHEDULER=${UBYHOST_ENABLE_SCHEDULER}; no separate worker container)"
      ;;
    *)
      echo "enabled in-process in Go app (UBYHOST_ENABLE_SCHEDULER=${UBYHOST_ENABLE_SCHEDULER:-1}; no separate worker container)"
      ;;
  esac
elif compose_has_python_app; then
  if docker compose exec -T ubyhost python -c \
    "from app import config; print('deployment=', config.DEPLOYMENT); print('ubyport_env=', config.UBYPORT_ENV); print('endpoint=', config.endpoint_for()); print('scheduler=', config.ENABLE_SCHEDULER); print('role=', config.ROLE); print('guest_pin=', config.GUEST_PIN_REQUIRED); print('public_base_url=', config.PUBLIC_BASE_URL); print('data_dir=', config.DATA_DIR)" \
    2>/dev/null; then
    :
  else
    echo "(ubyhost not running — start with ./scripts/deploy.sh)"
  fi

  echo ""
  echo "Background worker (WP06):"
  if docker compose exec -T worker python -c \
    "import os, time; print('worker.alive age (s)=', int(time.time() - os.path.getmtime('/data/worker.alive')))" \
    2>/dev/null; then
    :
  else
    echo "(worker not running or not alive — ./scripts/logs.sh worker)"
  fi
else
  echo "(no ubyhost-go or ubyhost service found in compose)"
fi

if [ -n "${UBYHOST_PUBLIC_BASE_URL:-}" ]; then
  echo ""
  echo "Public healthz (production omits deployment/ubyport_env labels):"
  curl -fsS "${UBYHOST_PUBLIC_BASE_URL%/}/healthz" || true
  echo ""
fi

echo "Disk:"
df -h / /var/lib/docker 2>/dev/null || df -h /
