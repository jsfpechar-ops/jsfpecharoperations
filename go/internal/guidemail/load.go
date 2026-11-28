package guidemail

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

// mustHaveKinds mirrors ai/leon_catalog.json must_have (guest guide "live" gate).
var mustHaveKinds = []string{"checkin", "wifi", "heating", "checkout", "emergency"}

// Load resolves guide links for guest mail without importing the web/ai package (avoids import cycles).
func Load(ctx context.Context, pool *pgxpool.Pool, publicBase string, aptID, reservationID int64) (*mailnotify.GuestGuide, error) {
	if pool == nil || aptID == 0 {
		return nil, nil
	}
	var token, extRaw string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(permalink_token,''), COALESCE(guide_external_url,'') FROM apartment WHERE id = $1`, aptID).
		Scan(&token, &extRaw); err != nil {
		return nil, fmt.Errorf("guidemail apartment %d: %w", aptID, err)
	}
	live, err := guideLive(ctx, pool, aptID)
	if err != nil {
		return nil, err
	}
	return mailnotify.ResolveGuestGuide(publicBase, strings.TrimSpace(token), reservationID, extRaw, live), nil
}

func guideLive(ctx context.Context, pool *pgxpool.Pool, aptID int64) (bool, error) {
	rows, err := pool.Query(ctx, `SELECT kind, state FROM guide_item WHERE apartment_id = $1`, aptID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	stateByKind := map[string]string{}
	for rows.Next() {
		var kind, state string
		if err := rows.Scan(&kind, &state); err != nil {
			return false, err
		}
		stateByKind[kind] = state
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	done := 0
	for _, kind := range mustHaveKinds {
		switch stateByKind[kind] {
		case "done", "skipped":
			done++
		}
	}
	return done == len(mustHaveKinds), nil
}
