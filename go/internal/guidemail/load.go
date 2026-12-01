package guidemail

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// Load resolves guide links for guest mail without importing the web/ai package (avoids import cycles).
func Load(ctx context.Context, pool *pgxpool.Pool, publicBase string, aptID, reservationID int64) (*mailnotify.GuestGuide, error) {
	if pool == nil || aptID == 0 {
		return nil, nil
	}
	var token, extRaw, guideToken string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(permalink_token,''), COALESCE(guide_external_url,''), COALESCE(guide_token,'') FROM apartment WHERE id = $1`, aptID).
		Scan(&token, &extRaw, &guideToken); err != nil {
		return nil, fmt.Errorf("guidemail apartment %d: %w", aptID, err)
	}
	live, err := guideLive(ctx, pool, aptID)
	if err != nil {
		return nil, err
	}
	return mailnotify.ResolveGuestGuide(publicBase, strings.TrimSpace(token), reservationID, extRaw, strings.TrimSpace(guideToken), live), nil
}

// guideLive matches Phase 3 guest visibility: apartment.guide_published and at least one Done card.
func guideLive(ctx context.Context, pool *pgxpool.Pool, aptID int64) (bool, error) {
	var published bool
	if err := pool.QueryRow(ctx, `SELECT guide_published FROM apartment WHERE id = $1`, aptID).Scan(&published); err != nil {
		return false, fmt.Errorf("guidemail apartment %d publish flag: %w", aptID, err)
	}
	if !published {
		return false, nil
	}
	var done int
	err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1 AND state = 'done'`, aptID).Scan(&done)
	if err != nil {
		return false, err
	}
	return done >= 1, nil
}
