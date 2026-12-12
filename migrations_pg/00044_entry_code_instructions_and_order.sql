-- +goose Up
-- Optional per-code guest instructions and custom arrival order for permanent entry codes + TTLock door code.
ALTER TABLE apartment_entry_code
    ADD COLUMN IF NOT EXISTS instructions TEXT;

ALTER TABLE apartment_entry_code
    DROP CONSTRAINT IF EXISTS apartment_entry_code_instructions_len;
ALTER TABLE apartment_entry_code
    ADD CONSTRAINT apartment_entry_code_instructions_len CHECK (instructions IS NULL OR char_length(instructions) <= 300);

ALTER TABLE apartment
    ADD COLUMN IF NOT EXISTS access_code_order TEXT;

ALTER TABLE apartment
    ADD COLUMN IF NOT EXISTS door_code_instructions TEXT;

ALTER TABLE apartment
    DROP CONSTRAINT IF EXISTS apartment_door_code_instructions_len;
ALTER TABLE apartment
    ADD CONSTRAINT apartment_door_code_instructions_len CHECK (door_code_instructions IS NULL OR char_length(door_code_instructions) <= 300);

-- +goose Down
ALTER TABLE apartment DROP CONSTRAINT IF EXISTS apartment_door_code_instructions_len;
ALTER TABLE apartment DROP COLUMN IF EXISTS door_code_instructions;
ALTER TABLE apartment DROP COLUMN IF EXISTS access_code_order;
ALTER TABLE apartment_entry_code DROP CONSTRAINT IF EXISTS apartment_entry_code_instructions_len;
ALTER TABLE apartment_entry_code DROP COLUMN IF EXISTS instructions;
