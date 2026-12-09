package stays

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

// TestReservationCreateEnqueuesPMSAvailability: POST /reservations on a
// Channex-mapped apartment must push availability=0 for the occupied nights.
// #1451 wired this for actions.CreateStay; the host calendar/stay form was
// the path that still left OTAs open.
func TestReservationCreateEnqueuesPMSAvailability(t *testing.T) {
	pool := dbPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	stamp := now.UTC().Format("2006-01-02T15:04:05") + "+00:00"
	var ownerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at)
		VALUES ('create-pms-host', 'x', 'host', 1, 1, $1) RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	seedLegalAcceptance(t, pool, ownerID, now)
	var entityID int64
	if err := pool.QueryRow(ctx, `INSERT INTO legal_entity (owner_user_id, name, created_at)
		VALUES ($1, 'Entity', $2) RETURNING id`, ownerID, stamp).Scan(&entityID); err != nil {
		t.Fatal(err)
	}
	var aptID int64
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, legal_entity_id, internal_name, permalink_token, automation_mode, submit_after_hours, active, created_at)
		VALUES ($1,$2,'PMS Flat','tok-create-pms','manual',24,1,$3) RETURNING id`, ownerID, entityID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO pms_property_map (apartment_id, owner_user_id, provider, external_property_id,
		   external_room_type_id, external_rate_plan_id, status, created_at, updated_at)
		 VALUES ($1, $2, 'channex', 'ext-create-p', 'ext-create-rt', 'ext-create-rp', 'active', $3, $3)`,
		aptID, ownerID, stamp); err != nil {
		t.Fatal(err)
	}

	d1 := now.AddDate(0, 0, 15).Format(time.DateOnly)
	d2 := now.AddDate(0, 0, 17).Format(time.DateOnly)
	mux := http.NewServeMux()
	Register(mux, pool, createGetenv, func() time.Time { return now },
		func(_ string, h http.HandlerFunc) http.Handler { return h })
	rec := createCSRFPost(t, mux, now, "nonce-pms-create", ownerID, map[string]string{
		"apartment_id":    strconvFormat(aptID),
		"date_from":       d1,
		"date_to":         d2,
		"expected_guests": "2",
	})
	if rec.Code != 303 {
		t.Fatalf("create status %d, want 303; body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/reservations/") {
		t.Fatalf("location %q", loc)
	}

	var payloadJSON string
	if err := pool.QueryRow(ctx,
		`SELECT payload_json FROM pms_ari_outbox WHERE owner_user_id = $1 AND apartment_id = $2 AND kind = 'availability' ORDER BY id DESC LIMIT 1`,
		ownerID, aptID,
	).Scan(&payloadJSON); err != nil {
		t.Fatalf("expected pms_ari_outbox row after host create, got err=%v", err)
	}
	var updates []pms.AvailabilityUpdate
	if err := json.Unmarshal([]byte(payloadJSON), &updates); err != nil || len(updates) != 1 || updates[0].Availability != 0 {
		t.Fatalf("expected compressed availability=0 for %s..%s, got %s", d1, d2, payloadJSON)
	}
}
