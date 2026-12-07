-- +goose Up
-- Host's preferred UI and e-mail language (cs, en, vi).
-- Goose-only additive column (TEXT nullable matches App/app/db.py goose-only
-- schema parity check; NULL and 'cs' both default to Czech via HostMailLanguage).
ALTER TABLE user_account ADD COLUMN IF NOT EXISTS lang TEXT DEFAULT 'cs' CHECK (lang IS NULL OR lang IN ('cs', 'en', 'vi'));

-- +goose Down
ALTER TABLE user_account DROP COLUMN IF EXISTS lang;
