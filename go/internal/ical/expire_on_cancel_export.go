package ical

import (
	"context"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ExpireOnCancel is claim.expire_on_cancel: it locks the guest link of a
// cancelled stay and fails its queued mail; nothing happens without a claim
// row. It only calls expireOnCancel (reconcile.go).
func ExpireOnCancel(ctx context.Context, pool *pgxpool.Pool, reservationID int64) error {
	return expireOnCancel(ctx, pool, reservationID)
}

// WarnIfGuestsRegistered is icalsync._warn_if_guests_registered: raises a
// cancelled_with_guests alert and queues mail/push when the cancelled stay has
// unfiled guests.
func WarnIfGuestsRegistered(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string,
	reservationID int64, dateFrom string, apartmentID int64, variant string) error {
	if getenv == nil {
		getenv = os.Getenv
	}
	return warnIfGuestsRegistered(ctx, pool, getenv, reservationRow{ID: reservationID, DateFrom: dateFrom}, apartmentID, variant)
}
