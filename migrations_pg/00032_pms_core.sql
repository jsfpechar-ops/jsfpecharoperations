-- +goose Up
-- PMS core (Channex WhiteLabel): workspace, property mapping, booking revision
-- log and the external source of a reservation. Additive only. Zero card,
-- passport or guest contact fields: guest contact stays masked in the provider.
-- Every table cascades on owner, apartment or reservation deletion.

CREATE TABLE IF NOT EXISTS pms_workspace (
    owner_user_id bigint PRIMARY KEY REFERENCES user_account(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_group_id text NOT NULL,
    created_at text NOT NULL,
    updated_at text NOT NULL
);

CREATE TABLE IF NOT EXISTS pms_property_map (
    apartment_id bigint PRIMARY KEY REFERENCES apartment(id) ON DELETE CASCADE,
    owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_property_id text NOT NULL,
    external_room_type_id text NOT NULL,
    external_rate_plan_id text NOT NULL,
    chat_enabled boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'pending',
    last_sync_at text,
    last_error text NOT NULL DEFAULT '',
    created_at text NOT NULL,
    updated_at text NOT NULL,
    CONSTRAINT pms_property_map_status_check CHECK (status IN ('pending','active','paused','error'))
);
CREATE UNIQUE INDEX IF NOT EXISTS pms_property_map_provider_property_uidx
    ON pms_property_map (provider, external_property_id);

CREATE TABLE IF NOT EXISTS pms_revision_log (
    revision_id text PRIMARY KEY,
    owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_booking_id text NOT NULL,
    status text NOT NULL,
    received_at text NOT NULL,
    acked_at text
);
CREATE INDEX IF NOT EXISTS pms_revision_log_received_idx ON pms_revision_log (received_at);

CREATE TABLE IF NOT EXISTS reservation_external_source (
    reservation_id bigint PRIMARY KEY REFERENCES reservation(id) ON DELETE CASCADE,
    owner_user_id bigint NOT NULL REFERENCES user_account(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_booking_id text NOT NULL,
    ota_name text NOT NULL DEFAULT '',
    ota_reservation_code text NOT NULL DEFAULT '',
    guest_country_iso text NOT NULL DEFAULT '',
    message_thread_id text NOT NULL DEFAULT '',
    created_at text NOT NULL,
    updated_at text NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS reservation_external_source_booking_uidx
    ON reservation_external_source (owner_user_id, provider, external_booking_id);

-- +goose Down
DROP TABLE IF EXISTS reservation_external_source;
DROP TABLE IF EXISTS pms_revision_log;
DROP TABLE IF EXISTS pms_property_map;
DROP TABLE IF EXISTS pms_workspace;
