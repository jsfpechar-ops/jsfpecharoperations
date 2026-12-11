package inbox

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/anthropic"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// GatewayDrafter implements Drafter and MetaDrafter via the in-process Go AI
// Gateway + Leon Inbox prompt/validator pipeline, enforcing canonical Guide
// publication (boolean apartment.guide_published = true), audience visibility
// ('everyone' for inquiries; 'everyone'/'booked' only for currently active
// reservations), and live non-PII <stay_context> from Postgres.
type GatewayDrafter struct {
	GW     *aigateway.Gateway
	Pool   *pgxpool.Pool
	Getenv func(string) string
	Now    func() time.Time
}

func (d GatewayDrafter) getenv(k string) string {
	if d.Getenv != nil {
		return d.Getenv(k)
	}
	return os.Getenv(k)
}

func (d GatewayDrafter) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Draft generates a grounded Leon reply draft for thread t.
func (d GatewayDrafter) Draft(ctx context.Context, ownerID int64, t Thread, msgs []Message) (Draft, error) {
	meta, err := d.DraftWithMeta(ctx, ownerID, t, msgs)
	if err != nil {
		return Draft{}, err
	}
	return meta.Draft, nil
}

// DraftWithMeta generates a grounded Leon reply draft along with its full
// validated verdict, merged cards, used card IDs, and workspace tone.
func (d GatewayDrafter) DraftWithMeta(ctx context.Context, ownerID int64, t Thread, msgs []Message) (DraftMeta, error) {
	if d.GW == nil || !d.GW.Enabled(ai.LeonFeature) {
		return DraftMeta{}, fmt.Errorf("inbox: leon gateway disabled")
	}
	hasEligibleBooking, err := d.isEligibleBooking(ctx, ownerID, t)
	if err != nil {
		return DraftMeta{}, fmt.Errorf("inbox: reservation eligibility check: %w", err)
	}
	wsCards, propCards, tone, err := d.loadContext(ctx, ownerID, t.ApartmentID, hasEligibleBooking)
	if err != nil {
		return DraftMeta{}, fmt.Errorf("inbox: load guide context: %w", err)
	}
	merged := ai.MergeWorkspaceAndPropertyCards(wsCards, propCards)

	stay := ai.InboxStayContext{Channel: t.Channel}
	propName := t.Channel
	if d.Pool != nil && hasEligibleBooking {
		sd, serr := LoadStayDetails(ctx, d.Pool, d.getenv("UBYHOST_PUBLIC_BASE_URL"), d.getenv, ownerID, t, d.now())
		if serr != nil {
			return DraftMeta{}, fmt.Errorf("inbox: load stay context: %w", serr)
		}
		if sd.HasStay {
			stay = sd.PromptContext(t.Channel)
			if sd.ApartmentName != "" {
				propName = sd.ApartmentName
			}
		}
	}

	policy := ai.LegacyAutonomyPolicy(tone.AutoReplyLevel)
	if d.Pool != nil {
		if policy, err = loadEffectiveLeonPolicy(ctx, d.Pool, ownerID, t.ApartmentID); err != nil {
			return DraftMeta{}, err
		}
	}

	system := ai.LeonInboxSystemBlocks(wsCards, propCards, propName, stay, tone)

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
		if strings.TrimSpace(m.Body) == "" {
			continue
		}
		history = append(history, anthropic.Message{Role: role, Content: m.Body})
	}
	if len(history) == 0 {
		return DraftMeta{}, fmt.Errorf("inbox: no guest messages to draft from")
	}
	key := "inbox:" + strconv.FormatInt(ownerID, 10)
	raw, err := d.GW.Structured().Call(ctx, ai.LeonFeature, system, history, ai.LeonSchema(), &key, ai.LeonMaxTokens)
	if err != nil {
		return DraftMeta{}, err
	}
	v := ai.LeonValidate(raw, merged, lastGuest)
	sources := make([]string, 0, len(v.Sources))
	for _, id := range v.Sources {
		sources = append(sources, "c"+strconv.FormatInt(id, 10))
	}
	// Never copy internal host_summary escalations into a guest-sendable draft body!
	draftBody := ""
	if v.Kind == "answer" && v.Reason == "" {
		draftBody = strings.TrimSpace(v.Text)
	}
	return DraftMeta{
		Draft:       Draft{Body: draftBody, Kind: v.Kind, Sources: sources},
		Verdict:     v,
		MergedCards: merged,
		UsedCardIDs: v.Sources,
		Tone:        tone,
		Policy:      policy,
	}, nil
}

// isEligibleBooking verifies that the thread's linked reservation currently
// exists, belongs to ownerID, is not cancelled, and is not archived.
func (d GatewayDrafter) isEligibleBooking(ctx context.Context, ownerID int64, t Thread) (bool, error) {
	if t.IsInquiry || t.ReservationID == nil || *t.ReservationID <= 0 {
		return false, nil
	}
	if d.Pool == nil {
		return true, nil
	}
	var eligible bool
	err := d.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM reservation r
		JOIN apartment a ON a.id = r.apartment_id
		WHERE r.id = $1 AND a.owner_user_id = $2
		  AND r.status NOT IN ('cancelled', 'canceled')
		  AND r.archived_at IS NULL
	)`, *t.ReservationID, ownerID).Scan(&eligible)
	return eligible, err
}

// loadContext enforces canonical Guide visibility ('everyone', 'booked' — never
// 'host') and boolean publication (a.guide_published = true), returning any DB
// error instead of silently dropping cards.
func (d GatewayDrafter) loadContext(ctx context.Context, ownerID int64, aptID *int64, hasBooking bool) (ws, prop []ai.LeonCard, tone ai.WorkspaceLeonTone, err error) {
	tone = ai.WorkspaceLeonTone{Tone: "friendly", CzechAddressing: "vykani", AutoReplyLevel: 1}
	if d.Pool == nil {
		return nil, nil, tone, nil
	}
	_ = d.Pool.QueryRow(ctx,
		`SELECT tone, czech_addressing, auto_reply_level FROM workspace_leon_settings WHERE owner_user_id = $1`,
		ownerID,
	).Scan(&tone.Tone, &tone.CzechAddressing, &tone.AutoReplyLevel)

	visFilter := `visibility = 'everyone'`
	if hasBooking {
		visFilter = `visibility IN ('everyone', 'booked')`
	}
	ws, err = d.queryCards(ctx, `SELECT id, kind, title, location, steps, watch_out, video_url
FROM guide_item WHERE owner_user_id = $1 AND apartment_id IS NULL AND state = 'done' AND `+visFilter+` ORDER BY sort_order, id`, ownerID)
	if err != nil {
		return nil, nil, tone, err
	}
	if aptID != nil && *aptID > 0 {
		prop, err = d.queryCards(ctx, `SELECT i.id, i.kind, i.title, i.location, i.steps, i.watch_out, i.video_url
FROM guide_item i JOIN apartment a ON a.id = i.apartment_id
WHERE a.owner_user_id = $1 AND i.apartment_id = $2 AND a.guide_published = true AND i.state = 'done' AND i.`+visFilter+` ORDER BY i.sort_order, i.id`, ownerID, *aptID)
		if err != nil {
			return nil, nil, tone, err
		}
	}
	return ws, prop, tone, nil
}

func (d GatewayDrafter) queryCards(ctx context.Context, query string, args ...any) ([]ai.LeonCard, error) {
	rows, err := d.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ai.LeonCard
	for rows.Next() {
		var c ai.LeonCard
		if err := rows.Scan(&c.ID, &c.Kind, &c.Title, &c.Location, &c.Steps, &c.WatchOut, &c.VideoURL); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
