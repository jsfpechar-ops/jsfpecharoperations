-- +goose Up
-- Cleaner turnover state for the zero-login cleaner action card (/cleaning/shared/{token}).
-- One row per cleaning_event, created on the cleaner's first tap. state is a non-PII enum
-- that Leon's stay context may read. issue_note_enc is the encrypted free-text note and is
-- wiped by cleaning.purge with the other cleaning notes.
CREATE TABLE cleaner_turnover_state (
    cleaning_event_id bigint PRIMARY KEY REFERENCES cleaning_event(id) ON DELETE CASCADE,
    state text NOT NULL DEFAULT 'scheduled',
    started_at text,
    ready_at text,
    issue_reported_at text,
    issue_note_enc text,
    revision bigint NOT NULL DEFAULT 1,
    updated_at text NOT NULL,
    CONSTRAINT cleaner_turnover_state_state_check
        CHECK (state IN ('scheduled', 'in_progress', 'ready', 'issue_reported'))
);

-- +goose Down
DROP TABLE IF EXISTS cleaner_turnover_state;
