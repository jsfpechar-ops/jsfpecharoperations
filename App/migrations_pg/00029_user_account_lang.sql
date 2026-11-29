-- +goose Up
-- Host's preferred UI and e-mail language (cs, en, vi).
-- Existing accounts default to cs; updated on sign-up, login and language switch.
ALTER TABLE user_account ADD COLUMN IF NOT EXISTS lang TEXT NOT NULL DEFAULT 'cs' CHECK (lang IN ('cs', 'en', 'vi'));

-- +goose Down
ALTER TABLE user_account DROP COLUMN IF EXISTS lang;
