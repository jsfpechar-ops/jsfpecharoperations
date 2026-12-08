-- +goose Up
-- Enforce idempotent provider message deduplication across overlapping sync workers.
CREATE UNIQUE INDEX IF NOT EXISTS idx_inbox_message_thread_ext
    ON public.inbox_message (owner_user_id, thread_id, external_message_id)
    WHERE external_message_id <> '';

-- +goose Down
DROP INDEX IF EXISTS public.idx_inbox_message_thread_ext;
