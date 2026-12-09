# 2144: Permanent Compose Env Forwarding & Docs for UbyHost Ultra PMS (Phase M3.1)

Status: done
Depends on: 2143 | Base commit: a81e14389 | Branch: cursor/ultra-m1-inbox-leon-compose-4302
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Forward the 7 white-label PMS / Channex environment variables as bare pass-through keys in `deploy/lightsail/docker-compose.yml` (`ubyhost-go`, inherited by `ubyhost-go-b` via `extends`), and document them with safe dark defaults in `deploy/lightsail/.env.example` and `docs/ENVIRONMENT.md`.

## 2. Context

In `deploy/lightsail/docker-compose.yml`, bare keys under `ubyhost-go.environment` pass through `.env` values only when set (never coercing unset to empty string). `ubyhost-go-b` extends `ubyhost-go`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `deploy/lightsail/docker-compose.yml` | edit | Add 7 bare pass-through PMS/Channex keys to `ubyhost-go.environment`. |
| `deploy/lightsail/.env.example` | edit | Add dormant Ultra PMS / Channex section with defaults (`UBYHOST_PMS_ENABLED=0`, `UBYHOST_ULTRA_PUBLIC=0`). |
| `docs/ENVIRONMENT.md` | edit | Add `## White-label PMS (UbyHost Ultra / Channex)` documentation table. |

## 4. Steps

1. Add bare keys `UBYHOST_PMS_ENABLED`, `UBYHOST_PMS_EMAILS`, `UBYHOST_ULTRA_PUBLIC`, `CHANNEX_BASE_URL`, `CHANNEX_API_KEY`, `CHANNEX_WEBHOOK_SECRET`, `CHANNEX_USER_ID` under `ubyhost-go.environment`.
2. Add documented dark defaults in `deploy/lightsail/.env.example`.
3. Document all 7 keys in `docs/ENVIRONMENT.md`.

## 5. Do not touch

- Do not commit secrets or flip feature flags on by default.

## 6. Commands

```bash
python3 scripts/context_lint.py 2>&1 | tail -20
```

## 7. Acceptance

- [x] All 7 bare keys present under `ubyhost-go.environment` (inherited by `ubyhost-go-b`).
- [x] `deploy/lightsail/.env.example` and `docs/ENVIRONMENT.md` document all 7 variables with dark defaults.
- [x] `python3 scripts/context_lint.py` passes.

## 8. Stop and ask

- Duplicate key or conflict in `docker-compose.yml`.

## 9. Report

Written in `docs/tasks/2144-report.md`.
