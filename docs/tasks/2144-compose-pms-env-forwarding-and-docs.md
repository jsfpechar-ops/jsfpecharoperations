# 2144: Permanent Compose Env Forwarding & Docs for UbyHost Ultra PMS (Phase M3.1)

Status: done
Depends on: 2143 | Base commit: a81e14389 | Branch: cursor/ultra-m1-inbox-leon-compose-4302

## 1. Objective

Forward the 7 white-label PMS / Channex environment variables as bare pass-through keys in `deploy/lightsail/docker-compose.yml` (`ubyhost-go`, inherited by `ubyhost-go-b` via `extends`), and document them with safe dark defaults in `deploy/lightsail/.env.example` and `docs/ENVIRONMENT.md`.

## 2. Files

| Path | Action | What |
|---|---|---|
| `deploy/lightsail/docker-compose.yml` | edit | Add bare keys `UBYHOST_PMS_ENABLED`, `UBYHOST_PMS_EMAILS`, `UBYHOST_ULTRA_PUBLIC`, `CHANNEX_BASE_URL`, `CHANNEX_API_KEY`, `CHANNEX_WEBHOOK_SECRET`, `CHANNEX_USER_ID` under `ubyhost-go.environment` (inherited by `ubyhost-go-b`). |
| `deploy/lightsail/.env.example` | edit | Add dormant Ultra PMS / Channex section with defaults (`UBYHOST_PMS_ENABLED=0`, `UBYHOST_ULTRA_PUBLIC=0`). |
| `docs/ENVIRONMENT.md` | edit | Add `## White-label PMS (UbyHost Ultra / Channex)` table covering all 7 variables. |

## 3. Acceptance criteria

- [x] All 7 bare keys present under `ubyhost-go.environment` (no `${VAR:-}` empty-string coercion) and inherited by `ubyhost-go-b`.
- [x] `deploy/lightsail/.env.example` documents all 7 keys with dark defaults.
- [x] `docs/ENVIRONMENT.md` documents all 7 keys and their defaults/impact.
- [x] `python3 scripts/context_lint.py` passes cleanly.
