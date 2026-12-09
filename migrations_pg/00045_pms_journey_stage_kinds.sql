-- +goose Up
-- Allow the access_ready, checkout_morning and post_stay_pulse OTA journey kinds
-- on pms_journey_message, and allow all five ota_*_sent stages on stay_event.
ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_kind_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_kind_check
    CHECK (kind IN ('welcome', 'reminder_24h', 'access_ready', 'checkout_morning', 'post_stay_pulse'));

ALTER TABLE public.stay_event DROP CONSTRAINT IF EXISTS stay_event_stage_check;
ALTER TABLE public.stay_event ADD CONSTRAINT stay_event_stage_check
    CHECK (stage IN (
        'created',
        'invited',
        'form_started',
        'form_complete',
        'door_code_issued',
        'filed',
        'accepted',
        'rejected',
        'fee_recorded',
        'exception_raised',
        'exception_resolved',
        'ota_welcome_sent',
        'ota_reminder_sent',
        'ota_access_ready_sent',
        'ota_checkout_morning_sent',
        'ota_post_stay_pulse_sent'
    ));

-- +goose Down
ALTER TABLE public.stay_event DROP CONSTRAINT IF EXISTS stay_event_stage_check;
ALTER TABLE public.stay_event ADD CONSTRAINT stay_event_stage_check
    CHECK (stage IN (
        'created',
        'invited',
        'form_started',
        'form_complete',
        'door_code_issued',
        'filed',
        'accepted',
        'rejected',
        'fee_recorded',
        'exception_raised',
        'exception_resolved'
    ));

ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_kind_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_kind_check
    CHECK (kind IN ('welcome', 'reminder_24h'));
