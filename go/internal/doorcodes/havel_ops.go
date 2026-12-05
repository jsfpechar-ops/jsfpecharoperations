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

// MarkRevoking transitions an owned stay's door_code row into the valid
// door_code.state revocation path:
//   - issued -> revoke_pending (picked up by the door_codes worker to delete the TTLock PIN)
//   - pending / retrying -> revoked (no PIN was created on the lock yet)
func MarkRevoking(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID int64, ts string) error {
	if pool == nil {
		return errors.New("database pool is nil")
	}
	tagIssued, err := pool.Exec(ctx,
		`UPDATE door_code SET state = $4, next_attempt_at = $3, updated_at = $3
		 WHERE reservation_id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)
		 AND state = $5`,
		reservationID, ownerID, ts, StateRevokePending, StateIssued)
	if err != nil {
		return err
	}
	tagPending, err := pool.Exec(ctx,
		`UPDATE door_code SET state = $4, revoked_at = $3, updated_at = $3
		 WHERE reservation_id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)
		 AND state IN ($5, $6)`,
		reservationID, ownerID, ts, StateRevoked, StatePending, StateRetrying)
	if err != nil {
		return err
	}
	if tagIssued.RowsAffected()+tagPending.RowsAffected() == 0 {
		return errors.New("no active door code found for this stay")
	}
	return nil
}

// RevokeTargetState returns the valid door_code.state transition target for
// revoking a code in state from, or "" when from cannot be revoked.
func RevokeTargetState(from string) string {
	switch from {
	case StateIssued:
		return StateRevokePending
	case StatePending, StateRetrying:
		return StateRevoked
	default:
		return ""
	}
}
