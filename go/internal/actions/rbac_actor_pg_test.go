package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

func TestActionsEnforceTeamRBACScopeAndActualActorAuditPG(t *testing.T) {
	pool := pgtestdb.Open(t)
	ctx := context.Background()

	var ownerID, memberID, apt1, apt2 int64
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('owner-act@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&ownerID)
	_ = pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, created_at)
		VALUES ('reception-act@ex.test', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`).Scan(&memberID)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt One', 1, 'tok-a1', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt1)
	_ = pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, created_at)
		VALUES ($1, 'Apt Two', 1, 'tok-a2', '2026-01-01T00:00:00Z') RETURNING id`, ownerID).Scan(&apt2)

	// 1. Cleaner / read_only MUST be denied CreateStay!
	cleaner := Actor{
		Type: ActorTeamMember, OwnerUserID: ownerID, ActorUserID: memberID,
		ActorUsername: "cleaner@ex.test", ActorRole: team.RoleCleaner, AllowedApartmentIDs: []int64{apt1},
	}
	if _, err := CreateStay(ctx, pool, cleaner, CreateStayInput{ApartmentID: apt1, DateFrom: "2026-12-10", DateTo: "2026-12-12", GuestCount: 2}, false); err == nil {
		t.Fatal("cleaner was allowed to CreateStay")
	} else {
		var ae *ActionError
		if !errors.As(err, &ae) || ae.Code != ErrForbidden {
			t.Fatalf("cleaner CreateStay err = %v, want ErrForbidden", err)
		}
	}

	// 2. Reception scoped to [apt1] MUST be denied CreateStay on apt2, allowed on apt1,
	//    and audit MUST record actual ActorUserID = memberID (NOT ownerID)!
	reception := Actor{
		Type: ActorTeamMember, OwnerUserID: ownerID, ActorUserID: memberID,
		ActorUsername: "reception-act@ex.test", ActorRole: team.RoleReception, AllowedApartmentIDs: []int64{apt1},
	}
	if _, err := CreateStay(ctx, pool, reception, CreateStayInput{ApartmentID: apt2, DateFrom: "2026-12-10", DateTo: "2026-12-12", GuestCount: 2}, false); err == nil {
		t.Fatal("reception scoped to apt1 was allowed to CreateStay on apt2")
	}
	created, err := CreateStay(ctx, pool, reception, CreateStayInput{ApartmentID: apt1, DateFrom: "2026-12-10", DateTo: "2026-12-12", GuestCount: 2}, false)
	if err != nil {
		t.Fatalf("reception CreateStay on apt1 failed: %v", err)
	}
	var auditActorID int64
	var auditActor string
	if err := pool.QueryRow(ctx, `SELECT actor_user_id, actor FROM audit WHERE owner_user_id = $1 AND action = 'stay_created' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&auditActorID, &auditActor); err != nil {
		t.Fatal(err)
	}
	if auditActorID != memberID {
		t.Fatalf("audit.actor_user_id = %d, want actual actor %d (owner=%d)", auditActorID, memberID, ownerID)
	}

	// 3. CancelStay by scoped reception on apt1 succeeds and records memberID!
	if _, err := CancelStay(ctx, pool, reception, created.Data.ReservationID, false); err != nil {
		t.Fatalf("reception CancelStay on apt1 failed: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT actor_user_id FROM audit WHERE owner_user_id = $1 AND action = 'action_cancel_stay' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&auditActorID); err != nil {
		t.Fatal(err)
	}
	if auditActorID != memberID {
		t.Fatalf("cancel audit.actor_user_id = %d, want %d", auditActorID, memberID)
	}
}
