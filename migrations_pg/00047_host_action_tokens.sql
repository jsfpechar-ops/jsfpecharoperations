-- +goose Up
-- Off-app one-tap action tokens (Slice 4A). The raw token only ever travels in the
-- link; this table keeps its HMAC-SHA256 hex digest. payload_json must hold no
-- personal data: the action executor looks the target up by target_id.
CREATE TABLE host_action_token (
    id bigserial PRIMARY KEY,
    token_hash text NOT NULL UNIQUE,
    tenant_id bigint NOT NULL,
    action_kind text NOT NULL,
    target_id text NOT NULL,
    payload_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT host_action_token_kind_check
        CHECK (action_kind IN ('leon_send_draft', 'ubyport_retry', 'cleaner_release_pin'))
);

CREATE INDEX host_action_token_tenant_expires_idx ON host_action_token (tenant_id, expires_at);
CREATE INDEX host_action_token_expires_idx ON host_action_token (expires_at);

-- +goose Down
DROP TABLE IF EXISTS host_action_token;
