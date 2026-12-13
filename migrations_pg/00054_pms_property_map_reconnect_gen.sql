-- +goose Up
-- reconnect_gen is a monotonically increasing per-row counter bumped every time
-- ReconnectApartmentAfterToken moves a map back to verifying. Probe and push outcomes
-- carry the generation they saw and ignore writes that would clobber a newer one.
ALTER TABLE pms_property_map
    ADD COLUMN reconnect_gen BIGINT NOT NULL DEFAULT 0;

ALTER TABLE pms_ari_outbox
    ADD COLUMN claimed_reconnect_gen BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE pms_ari_outbox DROP COLUMN claimed_reconnect_gen;
ALTER TABLE pms_property_map DROP COLUMN reconnect_gen;
