-- +goose Up
-- Server-recorded human approval binding for Action Plan proposals (brief 2144).
ALTER TABLE public.havel_action_proposal
    ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS canonical_digest text NOT NULL DEFAULT '' COLLATE pg_catalog."C",
    ADD COLUMN IF NOT EXISTS approved_by_user_id bigint REFERENCES public.user_account(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS approved_at text COLLATE pg_catalog."C",
    ADD COLUMN IF NOT EXISTS approval_expires_at text COLLATE pg_catalog."C",
    ADD COLUMN IF NOT EXISTS approval_digest text COLLATE pg_catalog."C";

-- +goose Down
ALTER TABLE public.havel_action_proposal
    DROP COLUMN IF EXISTS approval_digest,
    DROP COLUMN IF EXISTS approval_expires_at,
    DROP COLUMN IF EXISTS approved_at,
    DROP COLUMN IF EXISTS approved_by_user_id,
    DROP COLUMN IF EXISTS canonical_digest,
    DROP COLUMN IF EXISTS revision;
