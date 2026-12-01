-- +goose Up
-- Hot partial and FK indexes for host layout alerts, stays journey/list, and entity apartment counts.
-- Index-only and additive: previous image keeps working during rollback.
CREATE INDEX IF NOT EXISTS idx_email_outbox_reservation_claim
    ON email_outbox (reservation_id, id DESC)
    WHERE kind IN ('claim', 'claim_resend');

CREATE INDEX IF NOT EXISTS idx_apartment_owner_active
    ON apartment (owner_user_id)
    WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_apartment_legal_entity
    ON apartment (legal_entity_id)
    WHERE legal_entity_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_apartment_controller_entity
    ON apartment (data_controller_entity_id)
    WHERE data_controller_entity_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_alert_open_owner_created
    ON alert (owner_user_id, created_at DESC, id DESC)
    WHERE resolved_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reservation_apartment_active_date_to
    ON reservation (apartment_id, date_to)
    WHERE status = 'active' AND archived_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_reservation_apartment_active_date_to;
DROP INDEX IF EXISTS idx_alert_open_owner_created;
DROP INDEX IF EXISTS idx_apartment_controller_entity;
DROP INDEX IF EXISTS idx_apartment_legal_entity;
DROP INDEX IF EXISTS idx_apartment_owner_active;
DROP INDEX IF EXISTS idx_email_outbox_reservation_claim;
