-- +goose Up
-- Allow the access_ready, checkout_morning and post_stay_pulse OTA journey kinds
-- on pms_journey_message. The original inline CHECK (00040) only knew welcome and reminder_24h.
ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_kind_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_kind_check
    CHECK (kind IN ('welcome', 'reminder_24h', 'access_ready', 'checkout_morning', 'post_stay_pulse'));

-- +goose Down
ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_kind_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_kind_check
    CHECK (kind IN ('welcome', 'reminder_24h'));
