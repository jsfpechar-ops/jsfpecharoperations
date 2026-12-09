package actions

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func createStayTestApartment(t *testing.T, pool *pgxpool.Pool, name string) (int64, int64) {
	t.Helper()
	ctx := context.Background()
	stamp := "2026-12-01T10:00:00Z"
	var ownerID, entityID, aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ($1, 'x', 'host', 1, 1, $2) RETURNING id`, "stay-"+name, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (owner_user_id, name, created_at)
		VALUES ($1, 'Entity', $2) RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, permalink_token, automation_mode, submit_after_hours, active, created_at)
		VALUES ($1, $2, $3, $4, 'manual', 24, 1, $5) RETURNING id`, ownerID, entityID, name, "tok-"+name, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	return ownerID, aptID
}

func TestCreateStayOverlapPolicy(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	ownerID, aptID := createStayTestApartment(t, pool, "overlap")
	actor := Actor{Type: ActorHavel, OwnerUserID: ownerID}
	in := CreateStayInput{ApartmentID: aptID, DateFrom: "2027-05-01", DateTo: "2027-05-03", GuestCount: 2}
	if _, err := CreateStay(ctx, pool, actor, in, false); err != nil {
		t.Fatal(err)
	}
	warn, err := CreateStay(ctx, pool, actor, in, false)
	if err != nil || !warn.Data.Overlap {
		t.Fatalf("default warn policy: overlap=%v err=%v", warn.Data.Overlap, err)
	}
	rej := in
	rej.OverlapPolicy = OverlapReject
	_, err = CreateStay(ctx, pool, actor, rej, false)
	if ae, ok := AsActionError(err); !ok || ae.Code != ErrConflict {
		t.Fatalf("reject policy: want conflict, got %v", err)
	}
}

func TestCreateStayConcurrentIdempotencyKeyInsertsOnce(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	ownerID, aptID := createStayTestApartment(t, pool, "idem")
	actor := Actor{Type: ActorHavel, OwnerUserID: ownerID}
	in := CreateStayInput{ApartmentID: aptID, DateFrom: "2027-06-01", DateTo: "2027-06-03", IdempotencyKey: "same-key"}
	var wg sync.WaitGroup
	ids := make([]int64, 2)
	errs := make([]error, 2)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := CreateStay(ctx, pool, actor, in, false)
			ids[i], errs[i] = res.Data.ReservationID, err
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent create: %v", err)
		}
	}
	if ids[0] == 0 || ids[0] != ids[1] {
		t.Fatalf("ids=%v; want the same non-zero reservation", ids)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reservation WHERE apartment_id = $1 AND substr(date_from,1,10) = '2027-06-01'`, aptID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("reservations=%d; want 1", n)
	}
}

func TestCreateStayAvailabilityOutboxFailureIsSurfaced(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	ownerID, aptID := createStayTestApartment(t, pool, "pms")
	actor := Actor{Type: ActorHavel, OwnerUserID: ownerID}
	res, err := CreateStay(ctx, pool, actor, CreateStayInput{ApartmentID: aptID, DateFrom: "2027-07-01", DateTo: "2027-07-03"}, false)
	if err != nil || res.Data.AvailabilitySyncStatus != AvailabilitySyncUnmapped {
		t.Fatalf("unmapped apartment: status=%q err=%v", res.Data.AvailabilitySyncStatus, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pms_property_map (owner_user_id, apartment_id, provider, external_property_id, external_room_type_id, external_rate_plan_id, created_at, updated_at)
		VALUES ($1, $2, 'channex', 'prop-1', 'rt-1', 'rp-1', '2026-12-01T10:00:00Z', '2026-12-01T10:00:00Z')`, ownerID, aptID); err != nil {
		t.Fatal(err)
	}
	prev := enqueueAvailabilityTx
	t.Cleanup(func() { enqueueAvailabilityTx = prev })
	enqueueAvailabilityTx = func(context.Context, pgx.Tx, int64, int64, string, map[string]struct{}, time.Time) error {
		return errors.New("outbox unavailable")
	}
	res, err = CreateStay(ctx, pool, actor, CreateStayInput{ApartmentID: aptID, DateFrom: "2027-07-05", DateTo: "2027-07-07"}, false)
	if err != nil {
		t.Fatalf("stay must still be created: %v", err)
	}
	if res.Data.AvailabilitySyncStatus != AvailabilitySyncFailed || res.Data.AvailabilitySyncError != "outbox unavailable" || res.Data.ReservationID == 0 {
		t.Fatalf("failure not surfaced: %+v", res.Data)
	}
}

func TestPGIdempotencyStoreConcurrentRunExecutesOnce(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	ownerID, _ := createStayTestApartment(t, pool, "idem-store-race")
	actor := Actor{Type: ActorHavel, OwnerUserID: ownerID}
	store := PGIdempotencyStore{Pool: pool}
	now := time.Now().UTC()
	var calls atomic.Int32
	fn := func(context.Context) (int64, error) {
		calls.Add(1)
		time.Sleep(200 * time.Millisecond)
		return 42, nil
	}
	type result struct {
		val    int64
		replay bool
		err    error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			val, replay, err := RunIdempotent(ctx, store, actor, "havel.test_action", "race-key", time.Hour, now, fn)
			results[i] = result{val, replay, err}
		}(i)
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("fn executed %d times; want 1", n)
	}
	executed := 0
	for i, r := range results {
		switch {
		case r.err == nil && !r.replay && r.val == 42:
			executed++
		case r.err == nil && r.replay && r.val == 42:
		case errors.Is(r.err, ErrIdempotencyInProgress):
		default:
			t.Fatalf("caller %d: val=%d replay=%v err=%v", i, r.val, r.replay, r.err)
		}
	}
	if executed != 1 {
		t.Fatalf("callers that executed=%d; want 1", executed)
	}
}

func TestPGIdempotencyStoreErrorsPropagateAndFailureReleases(t *testing.T) {
	pool := actionsTestPool(t)
	ctx := context.Background()
	ownerID, _ := createStayTestApartment(t, pool, "idem-store-err")
	actor := Actor{Type: ActorHavel, OwnerUserID: ownerID}
	store := PGIdempotencyStore{Pool: pool}
	now := time.Now().UTC()
	const action, key = "havel.test_action", "err-key"

	_, _, err := RunIdempotent(ctx, store, actor, action, key, time.Hour, now, func(ctx context.Context) (int64, error) {
		if _, derr := pool.Exec(ctx, `DELETE FROM action_key WHERE owner_user_id = $1 AND action_name = $2 AND idempotency_key = $3`, ownerID, action, key); derr != nil {
			return 0, derr
		}
		return 7, nil
	})
	if !errors.Is(err, errIdempotencyReservationLost) {
		t.Fatalf("Complete failure must reach the caller: err=%v", err)
	}

	errBoom := errors.New("boom")
	if _, _, err = RunIdempotent(ctx, store, actor, action, key, time.Hour, now, func(context.Context) (int64, error) {
		return 0, errBoom
	}); !errors.Is(err, errBoom) {
		t.Fatalf("fn failure must reach the caller: err=%v", err)
	}
	val, replay, err := RunIdempotent(ctx, store, actor, action, key, time.Hour, now, func(context.Context) (int64, error) {
		return 9, nil
	})
	if err != nil || replay || val != 9 {
		t.Fatalf("retry after failed fn must execute again: val=%d replay=%v err=%v", val, replay, err)
	}
}
