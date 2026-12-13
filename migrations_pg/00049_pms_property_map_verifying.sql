-- +goose Up
-- Reconnected Channex property maps sit in 'verifying' until the first successful ARI push.
ALTER TABLE public.pms_property_map DROP CONSTRAINT IF EXISTS pms_property_map_status_check;
ALTER TABLE public.pms_property_map ADD CONSTRAINT pms_property_map_status_check
    CHECK (status IN ('pending', 'active', 'paused', 'error', 'verifying'));

-- +goose Down
UPDATE public.pms_property_map SET status = 'error' WHERE status = 'verifying';
ALTER TABLE public.pms_property_map DROP CONSTRAINT IF EXISTS pms_property_map_status_check;
ALTER TABLE public.pms_property_map ADD CONSTRAINT pms_property_map_status_check
    CHECK (status IN ('pending', 'active', 'paused', 'error'));
