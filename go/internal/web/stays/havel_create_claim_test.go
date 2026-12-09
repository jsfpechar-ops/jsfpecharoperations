package stays

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

func TestHavelCreateStayStartClaimEnqueuesOutbox(t *testing.T) {
	t.Setenv("UBYHOST_MAIL_BACKEND", "console")
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	stamp := isoStamp(now)
	var ownerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('havel-claim-host', 'x', 'host', 1, 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var entityID int64
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (owner_user_id, name, created_at)
		VALUES ($1, 'Entity', $2) RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	var aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, permalink_token, automation_mode, submit_after_hours, active, created_at)
		VALUES ($1,$2,'Claim flat','havelclaimtok','manual',24,1,$3) RETURNING id`, ownerID, entityID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		switch k {
		case "UBYHOST_MAIL_BACKEND":
			return "console"
		case "UBYHOST_SECRET_KEY":
			return createTestSecret
		case "UBYHOST_PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		case "UBYHOST_DATA_KEYS":
			return "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		case "UBYHOST_DATA_KEY_LEGACY":
			return "off"
		default:
			return createGetenv(k)
		}
	}
	p := &ai.HavelActionProposal{
		ID: "hp_claim_test",
		Steps: []ai.HavelProposalStep{{
			Type: "create_stay",
			Params: map[string]any{
				"property_id": aptID,
				"date_from":   "2026-08-01",
				"date_to":     "2026-08-03",
				"guests":      int64(2),
				"guest_email": " newguest@example.test ",
			},
		}},
	}
	// init() already set AfterCreateStayClaim to os.Getenv wrapper. Override with test getenv.
	prev := ai.AfterCreateStayClaim
	t.Cleanup(func() { ai.AfterCreateStayClaim = prev })
	ai.AfterCreateStayClaim = func(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID, apartmentID int64, aptName, email string, partySize int, at time.Time) (bool, error) {
		return startClaimAfterHavelCreateStayEnv(ctx, pool, ownerID, reservationID, apartmentID, aptName, email, partySize, at, getenv)
	}
	p.OwnerUserID = ownerID
	saved, err := ai.CopilotStore{Pool: pool}.SaveProposal(ctx, *p, now)
	if err != nil {
		t.Fatalf("save proposal: %v", err)
	}
	p.Revision = saved.Revision
	digest, err := ai.CanonicalProposalDigest(ownerID, p.Revision, p.Steps)
	if err != nil {
		t.Fatal(err)
	}
	p.ApprovedByUserID = ownerID
	p.ApprovalExpiresAt = now.Add(time.Hour).UTC().Format(time.RFC3339)
	p.ApprovalDigest = digest
	results, _, allOK := ai.ExecuteActionProposal(ctx, pool, ownerID, p, nil, "https://ubyhost.example", now)
	if !allOK || len(results) != 1 || !results[0].OK {
		t.Fatalf("execute: allOK=%v results=%+v", allOK, results)
	}
	rid, _ := results[0].Data["reservation_id"].(int64)
	if rid < 1 {
		t.Fatalf("missing reservation id: %+v", results[0])
	}
	var claimState string
	if err := pool.QueryRow(ctx, `SELECT state FROM reservation_claim WHERE reservation_id = $1`, rid).Scan(&claimState); err != nil {
		t.Fatal(err)
	}
	if claimState != claimStateProvisional {
		t.Fatalf("claim state %q, want provisional", claimState)
	}
	var outboxN int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM email_outbox WHERE idempotency_key = $1`,
		fmt.Sprintf("claim:%d:v1", rid)).Scan(&outboxN); err != nil || outboxN != 1 {
		t.Fatalf("claim outbox count=%d err=%v", outboxN, err)
	}
}
