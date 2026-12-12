-- +goose Up
-- Per-property TTLock door-code validity in whole hours before check-in (early)
-- and after check-out (late), each 0..6. Additive only: door_code_buffer_hours
-- stays in place for blue/green deploys and is backfilled into both columns.
ALTER TABLE apartment ADD COLUMN IF NOT EXISTS door_code_early_hours BIGINT DEFAULT 1 CHECK (door_code_early_hours IS NULL OR (door_code_early_hours >= 0 AND door_code_early_hours <= 6));
ALTER TABLE apartment ADD COLUMN IF NOT EXISTS door_code_late_hours BIGINT DEFAULT 1 CHECK (door_code_late_hours IS NULL OR (door_code_late_hours >= 0 AND door_code_late_hours <= 6));
UPDATE apartment SET door_code_early_hours = COALESCE(door_code_buffer_hours, 1), door_code_late_hours = COALESCE(door_code_buffer_hours, 1);

-- +goose Down
ALTER TABLE apartment DROP COLUMN IF EXISTS door_code_late_hours;
ALTER TABLE apartment DROP COLUMN IF EXISTS door_code_early_hours;
