package ai

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billingjob"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// AfterCreateStayClaim, when set, sends the guest claim mail after Copilot/MCP
// create_stay. Package stays wires this in init because ai cannot import stays.
var AfterCreateStayClaim func(ctx context.Context, pool *pgxpool.Pool, ownerID, reservationID, apartmentID int64, aptName, email string, partySize int, now time.Time) (ok bool, err error)

func maybeStartClaimAfterCreateStay(ctx context.Context, pool *pgxpool.Pool, ownerID, rid, pid int64, aptName, rawEmail string, guests *int64, ts string) {
	if AfterCreateStayClaim == nil || guests == nil || *guests < 1 || !billingjob.MailEnabled() {
		return
	}
	email := ubyport.NormaliseEmail(rawEmail)
	if email == "" {
		return
	}
	now, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		now = time.Now().UTC()
	}
	ok, err := AfterCreateStayClaim(ctx, pool, ownerID, rid, pid, aptName, email, int(*guests), now)
	if err != nil || !ok {
		return
	}
	recordHavelAudit(ctx, pool, ownerID, "guest_link_sent_on_create", fmt.Sprintf("reservation=%d", rid), ts)
}
