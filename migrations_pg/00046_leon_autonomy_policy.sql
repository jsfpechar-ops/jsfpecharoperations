-- +goose Up
-- Leon autonomy matrix: one policy row per workspace (apartment_id IS NULL)
-- and optional per-flat overrides. A flat row replaces the workspace row for
-- that flat. Missing rows fall back to workspace_leon_settings.auto_reply_level.
CREATE TABLE IF NOT EXISTS public.leon_autonomy_policy (
    id bigserial PRIMARY KEY,
    owner_user_id bigint NOT NULL REFERENCES public.user_account(id) ON DELETE CASCADE,
    apartment_id bigint REFERENCES public.apartment(id) ON DELETE CASCADE,
    mode text NOT NULL DEFAULT 'suggest' CHECK (mode IN ('suggest', 'autopilot')),
    wifi_checkin text NOT NULL DEFAULT 'auto_send' CHECK (wifi_checkin IN ('auto_send', 'suggest', 'escalate')),
    house_rules text NOT NULL DEFAULT 'auto_send' CHECK (house_rules IN ('auto_send', 'suggest', 'escalate')),
    early_late text NOT NULL DEFAULT 'suggest' CHECK (early_late IN ('auto_send', 'suggest', 'escalate')),
    extensions_pricing text NOT NULL DEFAULT 'suggest' CHECK (extensions_pricing IN ('auto_send', 'suggest', 'escalate')),
    cleaner_maintenance text NOT NULL DEFAULT 'suggest' CHECK (cleaner_maintenance IN ('auto_send', 'suggest', 'escalate')),
    complaints_refunds text NOT NULL DEFAULT 'escalate' CHECK (complaints_refunds = 'escalate'),
    confidence text NOT NULL DEFAULT 'strict' CHECK (confidence IN ('strict', 'balanced')),
    quiet_start text NOT NULL DEFAULT '22:00' CHECK (quiet_start ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    quiet_end text NOT NULL DEFAULT '07:30' CHECK (quiet_end ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    updated_at text NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_leon_autonomy_policy_workspace
    ON public.leon_autonomy_policy (owner_user_id) WHERE apartment_id IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_leon_autonomy_policy_apartment
    ON public.leon_autonomy_policy (owner_user_id, apartment_id) WHERE apartment_id IS NOT NULL;

-- Correction log: topic and action only. No guest text, so no retention line is needed.
CREATE TABLE IF NOT EXISTS public.leon_correction_log (
    id bigserial PRIMARY KEY,
    owner_user_id bigint NOT NULL REFERENCES public.user_account(id) ON DELETE CASCADE,
    apartment_id bigint REFERENCES public.apartment(id) ON DELETE SET NULL,
    topic text NOT NULL CHECK (topic IN ('wifi_checkin', 'house_rules', 'early_late', 'extensions_pricing', 'cleaner_maintenance', 'complaints_refunds')),
    action text NOT NULL CHECK (action IN ('guide_saved', 'topic_suggest')),
    created_at text NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS public.leon_correction_log;
DROP TABLE IF EXISTS public.leon_autonomy_policy;
