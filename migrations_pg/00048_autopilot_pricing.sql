-- +goose Up
-- Smart Pricing (Autopilot) per-apartment config and computed nightly price snapshots.
-- Snapshot rows are purged 90 days after computed_at by retention.PurgePMSData.
CREATE TABLE pms_autoprice_config (
    apartment_id bigint PRIMARY KEY,
    tenant_id bigint NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    floor_czk integer NOT NULL,
    base_czk integer NOT NULL,
    ceiling_czk integer NOT NULL,
    preset text NOT NULL DEFAULT 'balanced'
        CHECK (preset IN ('max_occupancy', 'balanced', 'max_rate')),
    same_day_cutoff_hour smallint NOT NULL DEFAULT 18,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE pms_autoprice_snapshot (
    id bigserial PRIMARY KEY,
    tenant_id bigint NOT NULL,
    apartment_id bigint NOT NULL,
    stay_date date NOT NULL,
    price_czk integer NOT NULL,
    min_stay smallint NOT NULL DEFAULT 1,
    reasons jsonb NOT NULL DEFAULT '[]'::jsonb,
    computed_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pms_autoprice_snapshot_apartment_date_key UNIQUE (apartment_id, stay_date)
);

CREATE INDEX pms_autoprice_snapshot_computed_at_idx ON pms_autoprice_snapshot (computed_at);

-- +goose Down
DROP TABLE IF EXISTS pms_autoprice_snapshot;
DROP TABLE IF EXISTS pms_autoprice_config;
