-- +goose Up
-- Explicit host toggle: guests see the UbyHost guide only when guide_published is on
-- and at least one card is Done (enforced in Go). Backfill keeps prior live guides on.
ALTER TABLE apartment ADD COLUMN IF NOT EXISTS guide_published BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE apartment a
SET guide_published = TRUE
WHERE (
  SELECT COUNT(DISTINCT gi.kind)
  FROM guide_item gi
  WHERE gi.apartment_id = a.id
    AND gi.kind IN ('checkin', 'wifi', 'heating', 'checkout', 'emergency')
    AND gi.state IN ('done', 'skipped')
) = 5;

-- +goose Down
ALTER TABLE apartment DROP COLUMN IF EXISTS guide_published;