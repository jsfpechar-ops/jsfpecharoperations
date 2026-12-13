-- +goose Up
-- Send-time revalidation refusal for the expanded journeys. A blocked row never reached
-- the OTA; JourneyRunner.recoverBlocked deletes it after one hour.
ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_state_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_state_check
    CHECK (state IN ('sending', 'sent', 'failed', 'unknown_outcome', 'blocked'));

-- +goose Down
UPDATE public.pms_journey_message SET state = 'failed', last_error = COALESCE(NULLIF(last_error, ''), 'rollback')
    WHERE state = 'blocked';
ALTER TABLE public.pms_journey_message DROP CONSTRAINT IF EXISTS pms_journey_message_state_check;
ALTER TABLE public.pms_journey_message ADD CONSTRAINT pms_journey_message_state_check
    CHECK (state IN ('sending', 'sent', 'failed', 'unknown_outcome'));
