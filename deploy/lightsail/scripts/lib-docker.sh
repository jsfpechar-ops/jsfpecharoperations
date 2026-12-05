#!/usr/bin/env bash
# Shared helpers for the backup scripts. Source it from deploy/lightsail.
# Compose service names, never container names: the container name depends on
# the project directory (ubyhost-ubyhost-go-1) and on the blue/green slot.

compose_has_go_app() {
  docker compose --profile go config --services 2>/dev/null | grep -x ubyhost-go >/dev/null
}

# One-off shell in a disposable Go app container (reads /data even when none are running).
ubyhost_app_run_sh() {
  local cmd="$1"
  if compose_has_go_app; then
    docker compose --profile go run --rm --no-deps -T --entrypoint sh ubyhost-go -c "$cmd"
  else
    echo "ERROR: no ubyhost-go service in compose." >&2
    return 1
  fi
}

# Space-separated services to stop around a destructive restore (PostgreSQL dumps).
ubyhost_restore_stop_services() {
  if compose_has_go_app; then
    printf '%s\n' "ubyhost-go ubyhost-go-b"
  fi
}

# In-container health check for the Go stack.
ubyhost_app_healthz_ok() {
  local svc
  svc="$(ubyhost_app_service)" || return 1
  docker compose --profile go exec -T "${svc}" \
    wget -qO- --timeout=3 http://127.0.0.1:8081/healthz >/dev/null 2>&1
}

# Live Go blue/green slot service from .go-slot (defaults to slot A = ubyhost-go).
ubyhost_live_go_service() {
  local s
  s="$(cat .go-slot 2>/dev/null || echo a)"
  if [ "${s}" = "b" ]; then
    printf '%s\n' ubyhost-go-b
  else
    printf '%s\n' ubyhost-go
  fi
}

# Print the compose service of the running Go app container: prefer the live Go
# slot from .go-slot when both slots are up (e.g. during blue/green overlap),
# then fall back to the other Go slot. Exit 1 when none is running.
ubyhost_app_service() {
  local live other svc
  live="$(ubyhost_live_go_service)"
  if [ "${live}" = ubyhost-go-b ]; then
    other=ubyhost-go
  else
    other=ubyhost-go-b
  fi
  for svc in "${live}" "${other}"; do
    if docker compose --profile go ps -q --status running "${svc}" 2>/dev/null | grep . >/dev/null; then
      printf '%s\n' "${svc}"
      return 0
    fi
  done
  return 1
}

# ubyhost_app_exec <command...>: run a command in the running Go app container.
ubyhost_app_exec() {
  local svc
  svc="$(ubyhost_app_service)" || return 1
  docker compose --profile go exec -T "${svc}" "$@"
}

ubyhost_container_ref() {
  if [ -n "${UBYHOST_CONTAINER:-}" ]; then
    printf '%s\n' "${UBYHOST_CONTAINER}"
    return 0
  fi
  local compose_dir="${1:?compose project directory}"
  local svc id
  svc="$(cd "${compose_dir}" && ubyhost_app_service)" || svc=""
  id=""
  if [ -n "${svc}" ]; then
    id="$(cd "${compose_dir}" && docker compose --profile go ps -q --status running "${svc}" 2>/dev/null | head -1)"
  fi
  if [ -z "${id}" ]; then
    echo "No running app container (ubyhost-go or ubyhost-go-b). From deploy/lightsail run: docker compose up -d" >&2
    echo "Or set UBYHOST_CONTAINER to the name from: docker compose ps" >&2
    return 1
  fi
  printf '%s\n' "${id}"
}
