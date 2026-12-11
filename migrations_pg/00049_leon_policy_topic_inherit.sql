-- +goose Up
-- A flat row stores 'inherit' for each topic it has not overridden, and for
-- confidence, so a later workspace change still reaches the flat. An explicit
-- flat value stays explicit even when it equals the workspace value.
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_wifi_checkin_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_wifi_checkin_check
    CHECK (wifi_checkin IN ('auto_send', 'suggest', 'escalate', 'inherit'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_house_rules_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_house_rules_check
    CHECK (house_rules IN ('auto_send', 'suggest', 'escalate', 'inherit'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_early_late_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_early_late_check
    CHECK (early_late IN ('auto_send', 'suggest', 'escalate', 'inherit'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_extensions_pricing_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_extensions_pricing_check
    CHECK (extensions_pricing IN ('auto_send', 'suggest', 'escalate', 'inherit'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_cleaner_maintenance_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_cleaner_maintenance_check
    CHECK (cleaner_maintenance IN ('auto_send', 'suggest', 'escalate', 'inherit'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_confidence_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_confidence_check
    CHECK (confidence IN ('strict', 'balanced', 'inherit'));

-- +goose Down
-- A flat 'inherit' takes the workspace value where a workspace row exists. Flats
-- with no workspace row fall back to the safe value: 'suggest' for topics and
-- 'strict' for confidence. The fallback UPDATE runs after the join UPDATE, so no
-- 'inherit' value survives into the CHECK re-add below.
UPDATE leon_autonomy_policy f SET wifi_checkin = w.wifi_checkin
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.wifi_checkin = 'inherit';
UPDATE leon_autonomy_policy SET wifi_checkin = 'suggest'
    WHERE apartment_id IS NOT NULL AND wifi_checkin = 'inherit';
UPDATE leon_autonomy_policy f SET house_rules = w.house_rules
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.house_rules = 'inherit';
UPDATE leon_autonomy_policy SET house_rules = 'suggest'
    WHERE apartment_id IS NOT NULL AND house_rules = 'inherit';
UPDATE leon_autonomy_policy f SET early_late = w.early_late
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.early_late = 'inherit';
UPDATE leon_autonomy_policy SET early_late = 'suggest'
    WHERE apartment_id IS NOT NULL AND early_late = 'inherit';
UPDATE leon_autonomy_policy f SET extensions_pricing = w.extensions_pricing
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.extensions_pricing = 'inherit';
UPDATE leon_autonomy_policy SET extensions_pricing = 'suggest'
    WHERE apartment_id IS NOT NULL AND extensions_pricing = 'inherit';
UPDATE leon_autonomy_policy f SET cleaner_maintenance = w.cleaner_maintenance
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.cleaner_maintenance = 'inherit';
UPDATE leon_autonomy_policy SET cleaner_maintenance = 'suggest'
    WHERE apartment_id IS NOT NULL AND cleaner_maintenance = 'inherit';
UPDATE leon_autonomy_policy f SET confidence = w.confidence
    FROM leon_autonomy_policy w
    WHERE f.apartment_id IS NOT NULL AND w.apartment_id IS NULL AND w.owner_user_id = f.owner_user_id
      AND f.confidence = 'inherit';
UPDATE leon_autonomy_policy SET confidence = 'strict'
    WHERE apartment_id IS NOT NULL AND confidence = 'inherit';
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_wifi_checkin_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_wifi_checkin_check
    CHECK (wifi_checkin IN ('auto_send', 'suggest', 'escalate'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_house_rules_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_house_rules_check
    CHECK (house_rules IN ('auto_send', 'suggest', 'escalate'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_early_late_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_early_late_check
    CHECK (early_late IN ('auto_send', 'suggest', 'escalate'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_extensions_pricing_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_extensions_pricing_check
    CHECK (extensions_pricing IN ('auto_send', 'suggest', 'escalate'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_cleaner_maintenance_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_cleaner_maintenance_check
    CHECK (cleaner_maintenance IN ('auto_send', 'suggest', 'escalate'));
ALTER TABLE leon_autonomy_policy DROP CONSTRAINT IF EXISTS leon_autonomy_policy_confidence_check;
ALTER TABLE leon_autonomy_policy ADD CONSTRAINT leon_autonomy_policy_confidence_check
    CHECK (confidence IN ('strict', 'balanced'));
