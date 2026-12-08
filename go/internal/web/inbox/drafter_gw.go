package inbox

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/anthropic"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// GatewayDrafter implements Drafter via the in-process Go AI Gateway + Leon
// Inbox prompt/validator pipeline, enforcing Guide publication and audience
// visibility rules and never leaking internal escalation summaries into guest
// reply bodies.
type GatewayDrafter struct {
	GW   *aigateway.Gateway
	Pool *pgxpool.Pool
}

// Draft generates a grounded Leon reply draft for thread t. Booked-only cards
// are exposed ONLY when t is linked to a confirmed reservation; unpublished
// apartment guides are excluded; non-answer escalations never populate Body.
func (d GatewayDrafter) Draft(ctx context.Context, ownerID int64, t Thread, msgs []Message) (Draft, error) {
	if d.GW == nil || !d.GW.Enabled(ai.LeonFeature) {
		return Draft{}, fmt.Errorf("inbox: leon gateway disabled")
	}
	hasBooking := t.ReservationID != nil && *t.ReservationID > 0 && !t.IsInquiry
	wsCards, propCards, tone := d.loadContext(ctx, ownerID, t.ApartmentID, hasBooking)
	merged := ai.MergeWorkspaceAndPropertyCards(wsCards, propCards)
	stay := ai.InboxStayContext{Channel: t.Channel}
	system := ai.LeonInboxSystemBlocks(wsCards, propCards, t.Channel, stay, tone)

	var history []anthropic.Message
	var lastGuest string
	for _, m := range msgs {
		if m.State == "draft" {
			continue
		}
		role := "assistant"
		if m.Sender == "guest" {
			role = "user"
			lastGuest = ai.LeonRedact(m.Body)
			history = append(history, anthropic.Message{Role: role, Content: ai.LeonUserTurn(lastGuest, "")})
			continue
		}
		history = append(history, anthropic.Message{Role: role, Content: m.Body})
	}
	if len(history) == 0 {
		return Draft{}, fmt.Errorf("inbox: no guest messages to draft from")
	}
	key := "inbox:" + strconv.FormatInt(ownerID, 10)
	raw, err := d.GW.Structured().Call(ctx, ai.LeonFeature, system, history, ai.LeonSchema(), &key, ai.LeonMaxTokens)
	if err != nil {
		return Draft{}, err
	}
	v := ai.LeonValidate(raw, merged, lastGuest)
	sources := make([]string, 0, len(v.Sources))
	for _, id := range v.Sources {
		sources = append(sources, "c"+strconv.FormatInt(id, 10))
	}
	// Never copy internal host_summary escalations into a guest-sendable draft body!
	if v.Kind != "answer" || v.Reason != "" {
		return Draft{Body: "", Kind: v.Kind, Sources: sources}, nil
	}
	return Draft{Body: strings.TrimSpace(v.Text), Kind: v.Kind, Sources: sources}, nil
}

// loadContext enforces Guide publication (a.guide_published = 1) and audience
// visibility ('all' for inquiries; 'all' + 'booked' only when linked to a
// confirmed reservation).
func (d GatewayDrafter) loadContext(ctx context.Context, ownerID int64, aptID *int64, hasBooking bool) (ws, prop []ai.LeonCard, tone ai.WorkspaceLeonTone) {
	tone = ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 1}
	if d.Pool == nil {
		return nil, nil, tone
	}
	_ = d.Pool.QueryRow(ctx,
		`SELECT tone, czech_addressing, auto_reply_level FROM workspace_leon_settings WHERE owner_user_id = $1`,
		ownerID,
	).Scan(&tone.Tone, &tone.CzechAddressing, &tone.AutoReplyLevel)

	visFilter := `visibility = 'all'`
	if hasBooking {
		visFilter = `visibility IN ('all', 'booked')`
	}
	ws = d.queryCards(ctx, `SELECT id, kind, title, location, steps, watch_out, video_url
FROM guide_item WHERE owner_user_id = $1 AND apartment_id IS NULL AND state = 'done' AND `+visFilter+` ORDER BY sort_order, id`, ownerID)
	if aptID != nil && *aptID > 0 {
		prop = d.queryCards(ctx, `SELECT i.id, i.kind, i.title, i.location, i.steps, i.watch_out, i.video_url
FROM guide_item i JOIN apartment a ON a.id = i.apartment_id
WHERE a.owner_user_id = $1 AND i.apartment_id = $2 AND a.guide_published = 1 AND i.state = 'done' AND i.`+visFilter+` ORDER BY i.sort_order, i.id`, ownerID, *aptID)
	}
	return ws, prop, tone
}

func (d GatewayDrafter) queryCards(ctx context.Context, query string, args ...any) []ai.LeonCard {
	rows, err := d.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ai.LeonCard
	for rows.Next() {
		var c ai.LeonCard
		if err := rows.Scan(&c.ID, &c.Kind, &c.Title, &c.Location, &c.Steps, &c.WatchOut, &c.VideoURL); err == nil {
			out = append(out, c)
		}
	}
	return out
}
