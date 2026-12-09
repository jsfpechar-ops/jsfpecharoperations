-- +goose Up
-- Recoverable Havel execution and shared action path (brief 2147).
-- Proposals gain an 'executing' state with a bounded lease; every step records
-- a durable outcome keyed by (proposal_id, revision, step_index) and a
-- deterministic operation_key. action_key gains an in-progress reservation.
ALTER TABLE public.havel_action_proposal
    DROP CONSTRAINT IF EXISTS havel_action_proposal_status_check;

ALTER TABLE public.havel_action_proposal
    ADD CONSTRAINT havel_action_proposal_status_check
    CHECK (status IN ('pending', 'executing', 'confirmed', 'cancelled', 'expired', 'failed'));

ALTER TABLE public.havel_action_proposal
    ADD COLUMN IF NOT EXISTS execution_lease_until text COLLATE pg_catalog."C";

CREATE TABLE IF NOT EXISTS public.havel_proposal_step_outcome (
    proposal_id text COLLATE pg_catalog."C" NOT NULL REFERENCES public.havel_action_proposal(id) ON DELETE CASCADE,
    revision bigint NOT NULL,
    step_index integer NOT NULL,
    operation_key text NOT NULL COLLATE pg_catalog."C",
    step_type text NOT NULL COLLATE pg_catalog."C",
    status text NOT NULL COLLATE pg_catalog."C",
    result_json text NOT NULL DEFAULT '{}' COLLATE pg_catalog."C",
    error_text text NOT NULL DEFAULT '' COLLATE pg_catalog."C",
    started_at text NOT NULL COLLATE pg_catalog."C",
    finished_at text COLLATE pg_catalog."C",
    CONSTRAINT havel_proposal_step_outcome_status_check CHECK (status IN ('executing', 'succeeded', 'failed')),
    PRIMARY KEY (proposal_id, revision, step_index),
    CONSTRAINT havel_proposal_step_outcome_operation_key_key UNIQUE (operation_key)
);

ALTER TABLE public.action_key
    ADD COLUMN IF NOT EXISTS state text NOT NULL DEFAULT 'completed' COLLATE pg_catalog."C",
    ADD COLUMN IF NOT EXISTS lease_until text COLLATE pg_catalog."C";

ALTER TABLE public.action_key
    ADD CONSTRAINT action_key_state_check CHECK (state IN ('in_progress', 'completed'));

-- +goose Down
ALTER TABLE public.action_key
    DROP CONSTRAINT IF EXISTS action_key_state_check;

ALTER TABLE public.action_key
    DROP COLUMN IF EXISTS lease_until,
    DROP COLUMN IF EXISTS state;

DROP TABLE IF EXISTS public.havel_proposal_step_outcome;

UPDATE public.havel_action_proposal
    SET status = 'pending'
    WHERE status = 'executing';

ALTER TABLE public.havel_action_proposal
    DROP COLUMN IF EXISTS execution_lease_until;

ALTER TABLE public.havel_action_proposal
    DROP CONSTRAINT IF EXISTS havel_action_proposal_status_check;

ALTER TABLE public.havel_action_proposal
    ADD CONSTRAINT havel_action_proposal_status_check
    CHECK (status IN ('pending', 'confirmed', 'cancelled', 'expired', 'failed'));
