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
// Inbox prompt/validator pipeline.
type GatewayDrafter struct {
	GW   *aigateway.Gateway
	Pool *pgxpool.Pool
}

// Draft generates a grounded Leon reply draft for thread t from the owner's
// workspace-default and property guide cards, validated through ai.LeonValidate.
func (d GatewayDrafter) Draft(ctx context.Context, ownerID int64, t Thread, msgs []Message) (Draft, error) {
	if d.GW == nil || !d.GW.Enabled(ai.LeonFeature) {
		return Draft{}, fmt.Errorf("inbox: leon gateway disabled")
	}
	wsCards, propCards, tone := d.loadContext(ctx, ownerID, t.ApartmentID)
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
	body := strings.TrimSpace(v.Text)
	if body == "" && v.Summary != "" {
		body = v.Summary
	}
	return Draft{Body: body, Kind: v.Kind, Sources: sources}, nil
}

func (d GatewayDrafter) loadContext(ctx context.Context, ownerID int64, aptID *int64) (ws, prop []ai.LeonCard, tone ai.WorkspaceLeonTone) {
	tone = ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 1}
	if d.Pool == nil {
		return nil, nil, tone
	}
	_ = d.Pool.QueryRow(ctx,
		`SELECT tone, czech_addressing, auto_reply_level FROM workspace_leon_settings WHERE owner_user_id = $1`,
		ownerID,
	).Scan(&tone.Tone, &tone.CzechAddressing, &tone.AutoReplyLevel)

	ws = d.queryCards(ctx, `SELECT id, kind, title, location, steps, watch_out, video_url
FROM guide_item WHERE owner_user_id = $1 AND apartment_id IS NULL AND state = 'done' ORDER BY sort_order, id`, ownerID)
	if aptID != nil && *aptID > 0 {
		prop = d.queryCards(ctx, `SELECT i.id, i.kind, i.title, i.location, i.steps, i.watch_out, i.video_url
FROM guide_item i JOIN apartment a ON a.id = i.apartment_id
WHERE a.owner_user_id = $1 AND i.apartment_id = $2 AND i.state = 'done' ORDER BY i.sort_order, i.id`, ownerID, *aptID)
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
