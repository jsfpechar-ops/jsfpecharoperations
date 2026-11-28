-- +goose Up
-- Per-property door-code validity margin in whole hours: 1 (default: 1 h before
-- check-in and 1 h after check-out) or 0 (exact check-in and check-out times).
-- Goose-only additive column (BIGINT nullable matches App/app/db.py goose-only
-- schema parity check; NULL and 1 both mean the default 1 h buffer).
ALTER TABLE apartment ADD COLUMN IF NOT EXISTS door_code_buffer_hours BIGINT DEFAULT 1 CHECK (door_code_buffer_hours IS NULL OR door_code_buffer_hours IN (0, 1));

-- +goose Down
ALTER TABLE apartment DROP COLUMN IF EXISTS door_code_buffer_hours;
