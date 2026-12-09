-- +goose Up
-- PR #1453 review fixes:
-- 1. Expiring single-use team invites + unique active membership per (workspace, member_user_id).
-- 2. Explicit unassigned state for pooled multi-unit bookings that cannot fit a single physical unit.
-- 3. Channel binding (ALL/BDC/ABB/VRB/DIRECT) on property_rate_plan for OTA-specific outbound pricing.

ALTER TABLE public.workspace_member
    ADD COLUMN IF NOT EXISTS invite_expires_at text NOT NULL DEFAULT '' COLLATE pg_catalog."C";

CREATE UNIQUE INDEX IF NOT EXISTS idx_workspace_member_active_user
    ON public.workspace_member (owner_user_id, member_user_id)
    WHERE status = 'active' AND member_user_id IS NOT NULL;

ALTER TABLE public.reservation
    ADD COLUMN IF NOT EXISTS space_category_id bigint REFERENCES public.pms_space_category(id) ON DELETE SET NULL;

ALTER TABLE public.reservation
    ADD COLUMN IF NOT EXISTS unit_assignment_state text NOT NULL DEFAULT 'assigned' COLLATE pg_catalog."C";

ALTER TABLE public.reservation DROP CONSTRAINT IF EXISTS reservation_unit_assignment_state_check;
ALTER TABLE public.reservation ADD CONSTRAINT reservation_unit_assignment_state_check
    CHECK (unit_assignment_state IN ('assigned', 'unassigned'));

CREATE INDEX IF NOT EXISTS idx_reservation_unassigned_category
    ON public.reservation (space_category_id, date_from, date_to)
    WHERE unit_assignment_state = 'unassigned' AND archived_at IS NULL;

ALTER TABLE public.property_rate_plan
    ADD COLUMN IF NOT EXISTS channel_code text NOT NULL DEFAULT 'ALL' COLLATE pg_catalog."C";

ALTER TABLE public.property_rate_plan DROP CONSTRAINT IF EXISTS property_rate_plan_channel_code_check;
ALTER TABLE public.property_rate_plan ADD CONSTRAINT property_rate_plan_channel_code_check
    CHECK (channel_code IN ('ALL', 'BDC', 'ABB', 'VRB', 'DIRECT'));

-- +goose Down
ALTER TABLE public.property_rate_plan DROP CONSTRAINT IF EXISTS property_rate_plan_channel_code_check;
ALTER TABLE public.property_rate_plan DROP COLUMN IF EXISTS channel_code;
DROP INDEX IF EXISTS public.idx_reservation_unassigned_category;
ALTER TABLE public.reservation DROP CONSTRAINT IF EXISTS reservation_unit_assignment_state_check;
ALTER TABLE public.reservation DROP COLUMN IF EXISTS unit_assignment_state;
ALTER TABLE public.reservation DROP COLUMN IF EXISTS space_category_id;
DROP INDEX IF EXISTS public.idx_workspace_member_active_user;
ALTER TABLE public.workspace_member DROP COLUMN IF EXISTS invite_expires_at;
