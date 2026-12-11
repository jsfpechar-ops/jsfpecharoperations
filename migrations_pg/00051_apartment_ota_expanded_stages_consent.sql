-- +goose Up
-- Per-property opt-in for the expanded OTA journeys (access_ready, checkout_morning,
-- post_stay_pulse). Off by default; the global JourneyRunner.ExpandedStages gate stays closed.
ALTER TABLE public.apartment
    ADD COLUMN IF NOT EXISTS ota_expanded_stages_enabled boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE public.apartment DROP COLUMN IF EXISTS ota_expanded_stages_enabled;
