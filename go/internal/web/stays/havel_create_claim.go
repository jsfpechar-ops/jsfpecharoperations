package stays

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func init() {
	ai.AfterCreateStayClaim = startClaimAfterHavelCreateStay
}

func startClaimAfterHavelCreateStay(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID, apartmentID int64, aptName, email string, partySize int, now time.Time) (bool, error) {
	return startClaimAfterHavelCreateStayEnv(ctx, pool, ownerID, reservationID, apartmentID, aptName, email, partySize, now, os.Getenv)
}

func startClaimAfterHavelCreateStayEnv(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID, apartmentID int64, aptName, email string, partySize int, now time.Time, getenv func(string) string) (bool, error) {
	var permalink string
	var legalEntityID *int64
	err := pool.QueryRow(ctx,
		`SELECT COALESCE(permalink_token,''), legal_entity_id FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
		apartmentID, ownerID).Scan(&permalink, &legalEntityID)
	if err != nil {
		return false, err
	}
	ok, _, _, cerr := StartClaim(ctx,
		ClaimSeedDeps{Pool: pool, Getenv: getenv, Now: func() time.Time { return now }},
		SeedReservation{ID: reservationID, ApartmentID: apartmentID, Status: "active"},
		SeedApartment{ID: apartmentID, OwnerUserID: ownerID, Name: aptName, PermalinkToken: permalink, LegalEntityID: legalEntityID},
		email, partySize, "en", false)
	if cerr != nil {
		log.Printf("havel create_stay: claim mail failed, reservation=%d: %v", reservationID, cerr)
		return false, cerr
	}
	return ok, nil
}
