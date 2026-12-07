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
if compose_has_go_app; then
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
else
  echo "(no ubyhost-go service found in compose)"
fi

if [ -n "${UBYHOST_PUBLIC_BASE_URL:-}" ]; then
  echo ""
  echo "Public healthz (production omits deployment/ubyport_env labels):"
  curl -fsS "${UBYHOST_PUBLIC_BASE_URL%/}/healthz" || true
  echo ""
fi

echo "Disk:"
df -h / /var/lib/docker 2>/dev/null || df -h /
