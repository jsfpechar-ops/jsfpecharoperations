package doorcodes

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

// QueuePending queues a new pending door_code row for an owned stay whose
// property has a smart lock configured. Kept inside package doorcodes so every
// write to door_code lives under the door_code state machine boundary.
func QueuePending(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID int64, ts string) error {
	var aptID int64
	var lockID, df, dt string
	if err := pool.QueryRow(ctx,
		`SELECT r.apartment_id, COALESCE(a.lock_id,''), substr(r.date_from,1,10), substr(r.date_to,1,10)
		 FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		 WHERE r.id = $1 AND a.owner_user_id = $2`, reservationID, ownerID,
	).Scan(&aptID, &lockID, &df, &dt); err != nil || lockID == "" {
		return errors.New("no smart lock linked to this stay's property")
	}
	_, err := pool.Exec(ctx,
		`INSERT INTO door_code (reservation_id, apartment_id, lock_id, state, valid_from, valid_to, created_at, updated_at)
		 VALUES ($1, $2, $3, 'pending', $4, $5, $6, $6)`,
		reservationID, aptID, lockID, df+"T14:00:00Z", dt+"T11:00:00Z", ts,
	)
	return err
}

// MarkRevoking marks an owned stay's pending or issued door_code row for revocation.
func MarkRevoking(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID int64, ts string) error {
	tag, err := pool.Exec(ctx,
		`UPDATE door_code SET state = 'revoking', updated_at = $3
		 WHERE reservation_id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)
		 AND state IN ('issued','pending')`, reservationID, ownerID, ts)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("no active door code found for this stay")
	}
	return nil
}
