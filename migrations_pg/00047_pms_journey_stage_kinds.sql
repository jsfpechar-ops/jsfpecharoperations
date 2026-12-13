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
-- Data-preserving rollback: no user row is deleted. OTA stage rows are relabelled to
-- the legacy stage 'invited'; the original stage is still recoverable from meta_json.kind.
-- +goose StatementBegin
DO $$
DECLARE
    relabelled integer;
BEGIN
    UPDATE public.stay_event
    SET stage = 'invited'
    WHERE stage IN ('ota_welcome_sent', 'ota_reminder_sent', 'ota_access_ready_sent',
                    'ota_checkout_morning_sent', 'ota_post_stay_pulse_sent');
    GET DIAGNOSTICS relabelled = ROW_COUNT;
    RAISE NOTICE 'pms journey rollback: relabelled % stay_event rows to invited', relabelled;
END $$;
-- +goose StatementEnd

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

-- Narrowing the kind CHECK would need either a relabel (which collides with
-- UNIQUE(reservation_id, kind)) or a delete, so it is reinstated only when no row uses the expanded kinds.
-- +goose StatementBegin
DO $$
DECLARE
    kept integer;
BEGIN
    SELECT COUNT(*) INTO kept FROM public.pms_journey_message WHERE kind NOT IN ('welcome', 'reminder_24h');
    IF kept = 0 THEN
        ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_kind_check;
        ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_kind_check
            CHECK (kind IN ('welcome', 'reminder_24h'));
    ELSE
        RAISE NOTICE 'pms journey rollback: kept pms_journey_message_kind_check wide, % rows use the expanded kinds', kept;
    END IF;
END $$;
-- +goose StatementEnd
