-- +goose Up
-- Who dispatched a Leon-authored reply, recorded when the draft is claimed for send.
-- Receipts, shadow graduation, and admin counters read this instead of the tenant-wide
-- autopilot policy at query time. NULL on host-written rows and on rows sent before this
-- migration (those are not backfilled: the actor was never recorded).
ALTER TABLE public.inbox_message ADD COLUMN IF NOT EXISTS send_actor text;
ALTER TABLE public.inbox_message ADD CONSTRAINT inbox_message_send_actor_check
    CHECK (send_actor IS NULL OR send_actor IN ('leon_auto', 'host_manual_approve', 'host_manual_send'));

-- +goose Down
ALTER TABLE public.inbox_message DROP CONSTRAINT IF EXISTS inbox_message_send_actor_check;
ALTER TABLE public.inbox_message DROP COLUMN IF EXISTS send_actor;
