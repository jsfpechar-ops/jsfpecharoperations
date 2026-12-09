# 2144 Report — Compose PMS Env Forwarding & Docs

## Files changed
- `deploy/lightsail/docker-compose.yml`
- `deploy/lightsail/.env.example`
- `docs/ENVIRONMENT.md`

## Verification
- Compose environment key uniqueness & presence check passed (all 7 bare keys present under `ubyhost-go`, inherited by `ubyhost-go-b` via `extends`).
- `python3 scripts/context_lint.py` OK.

## Acceptance
- [x] All 7 bare keys forwarded.
- [x] `.env.example` and `docs/ENVIRONMENT.md` updated with dark defaults.
- [x] Context lint clean.
