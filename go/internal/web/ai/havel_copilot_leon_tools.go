package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/agentruntime"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/briefing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/intake"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/trustladder"
)

// AgenticCopilotTools returns read-only operational spine tools (canonical
// exceptions, live Zero-Touch Rate funnel, and deterministic UbyPort readiness)
// shared by Havel Copilot and the UbyHost MCP server.
func AgenticCopilotTools() []aigateway.ToolDef {
	return []aigateway.ToolDef{
		{
			Name:        "draft_guide_card_from_question",
			Description: "Turn an escalated guest question into a host-reviewable guide card draft (state check, visible to booked guests after host review).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"question_id":{"type":"integer"},"answer_hint":{"type":"string"}},"required":["question_id"]}`),
		},
		{
			Name:        "get_trust_ladder_status",
			Description: "Return each property's Property Trust Ladder level (manual, supervised, autopilot) and whether it is ready to graduate, based on the live Zero-Touch window.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"window_days":{"type":"integer","description":"Lookback window in days (default 30, max 365)."}}}`),
		},
		{
			Name:        "list_exceptions",
			Description: "List open operational exceptions across alerts, Leon guest questions, and failed door codes using the canonical 12-code severity & fixer model.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "get_zero_touch_summary",
			Description: "Return the live Zero-Touch Rate (percentage of stays completing registration, filing, and access with zero host intervention) and funnel metrics over the requested window.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"window_days":{"type":"integer","description":"Lookback window in days (default 30, max 365)."}}}`),
		},
		{
			Name:        "check_filing_readiness",
			Description: "Deterministically evaluate whether a stay is ready for UbyPort reporting (statutory 3-working-day deadline, hard -6h cap, credentials, guest completeness, and exact blockers).",
			Parameters:  json.RawMessage(`{"type":"object","required":["reservation_id"],"properties":{"reservation_id":{"type":"integer"}}}`),
		},
		{
			Name:        "get_daily_briefing",
			Description: "Return a unified daily host morning briefing (next 48h arrivals, critical & open exceptions, 30-day zero-touch rate, and properties ready for Autopilot).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
		},
		{
			Name:        "parse_booking_email",
			Description: "Deterministically parse a pasted Airbnb, Booking.com, or direct booking confirmation email into structured check-in/check-out dates, nights, guest count, and confirmation code for a create_stay proposal.",
			Parameters:  json.RawMessage(`{"type":"object","required":["raw_text"],"properties":{"raw_text":{"type":"string"}}}`),
		},
	}
}

// LeonCopilotTools returns read tools giving Havel Copilot and the UbyHost MCP
// visibility into Leon guest questions and property guide cards.
func LeonCopilotTools() []aigateway.ToolDef {
	return []aigateway.ToolDef{
		{
			Name:        "list_guest_questions",
			Description: "List questions guests asked Leon (the guest assistant) that were escalated to the host, including status (open/answered/dismissed) and property.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"},"status":{"type":"string","enum":["open","answered","dismissed","all"]},"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "list_property_guide_cards",
			Description: "Inspect the published and draft guest guide cards that Leon uses to answer guest questions for a property (Wi-Fi, check-in, parking, house rules, emergency).",
			Parameters:  json.RawMessage(`{"type":"object","required":["property_id"],"properties":{"property_id":{"type":"integer"}}}`),
		},
	}
}

// ExecuteLeonCopilotTool handles Leon-specific read tools, strictly scoped to tc.OwnerID.
func ExecuteLeonCopilotTool(ctx context.Context, tc *CopilotToolContext, name string, args map[string]any) (any, bool, error) {
	switch name {
	case "list_guest_questions":
		out, err := toolListGuestQuestions(ctx, tc, args)
		return out, true, err
	case "list_property_guide_cards":
		out, err := toolListPropertyGuideCards(ctx, tc, args)
		return out, true, err
	case "list_exceptions":
		lim := argInt(args, "limit", 25, 1, 100)
		res, err := actions.ListExceptions(ctx, tc.Pool, actions.Actor{Type: actions.ActorHavel, OwnerUserID: tc.OwnerID}, lim)
		return res.Data, true, err
	case "get_zero_touch_summary":
		days := argInt(args, "window_days", 30, 1, 365)
		res, err := actions.GetZeroTouchSummary(ctx, tc.Pool, actions.Actor{Type: actions.ActorHavel, OwnerUserID: tc.OwnerID}, days, tc.Now)
		return res.Data, true, err
	case "check_filing_readiness":
		rid, ok := argInt64(args, "reservation_id")
		if !ok {
			return nil, true, fmt.Errorf("reservation_id is required")
		}
		res, err := actions.CheckFilingReadiness(ctx, tc.Pool, actions.Actor{Type: actions.ActorHavel, OwnerUserID: tc.OwnerID}, rid, tc.Now)
		return res.Data, true, err
	case "draft_guide_card_from_question":
		qid, ok := argInt64(args, "question_id")
		if !ok {
			return nil, true, fmt.Errorf("question_id is required")
		}
		out, err := agentruntime.DraftGuideCardFromQuestion(ctx, tc.Pool, tc.OwnerID, qid, argStr(args, "answer_hint"), tc.Now)
		return out, true, err
	case "get_trust_ladder_status":
		out, err := trustladder.PortfolioStatus(ctx, tc.Pool, tc.OwnerID, argInt(args, "window_days", 30, 1, 365), tc.Now)
		return out, true, err
	case "get_daily_briefing":
		out, err := briefing.BuildDailyBriefing(ctx, tc.Pool, tc.OwnerID, tc.Now)
		return out, true, err
	case "parse_booking_email":
		raw := argStr(args, "raw_text")
		if raw == "" {
			return nil, true, fmt.Errorf("raw_text is required")
		}
		return intake.ParseBookingEmail(raw, tc.Now), true, nil
	default:
		return nil, false, nil
	}
}

func toolListGuestQuestions(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	lim := argInt(args, "limit", 15, 1, 30)
	conds := []string{"a.owner_user_id = $1"}
	qArgs := []any{tc.OwnerID}
	addArg := func(v any) string {
		qArgs = append(qArgs, v)
		return fmt.Sprintf("$%d", len(qArgs))
	}
	if pid, ok := argInt64(args, "property_id"); ok {
		conds = append(conds, "q.apartment_id = "+addArg(pid))
	}
	st := argStr(args, "status")
	if st == "" {
		st = "open"
	}
	if st != "all" {
		conds = append(conds, "q.status = "+addArg(st))
	}
	qArgs = append(qArgs, lim)
	sql := fmt.Sprintf(`SELECT q.id, q.apartment_id, a.internal_name, COALESCE(gc.reservation_id, 0),
	       q.status, COALESCE(q.summary,''), q.created_at
	FROM guest_question q
	JOIN apartment a ON a.id = q.apartment_id
	LEFT JOIN guest_chat gc ON gc.id = q.chat_id
	WHERE %s ORDER BY q.id DESC LIMIT $%d`, strings.Join(conds, " AND "), len(qArgs))
	rows, err := tc.Pool.Query(ctx, sql, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []map[string]any
	for rows.Next() {
		var id, aptID, rid int64
		var aptName, status, summary, created string
		if err := rows.Scan(&id, &aptID, &aptName, &rid, &status, &summary, &created); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"question_id": id, "property_id": aptID, "property_name": aptName,
			"reservation_id": rid, "status": status, "summary": clipRunes(summary, 200),
			"created_at": created, "url": fmt.Sprintf("/apartments/%d/leon", aptID),
		})
	}
	return map[string]any{"count": len(items), "questions": items}, rows.Err()
}

func toolListPropertyGuideCards(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	pid, ok := argInt64(args, "property_id")
	if !ok {
		return nil, fmt.Errorf("property_id is required")
	}
	var aptName string
	var leonOn int64
	if err := tc.Pool.QueryRow(ctx,
		`SELECT internal_name, COALESCE(leon_enabled, 0) FROM apartment WHERE id = $1 AND owner_user_id = $2`,
		pid, tc.OwnerID,
	).Scan(&aptName, &leonOn); err != nil {
		return nil, fmt.Errorf("property not found")
	}
	rows, err := tc.Pool.Query(ctx,
		`SELECT id, kind, COALESCE(title,''), state, COALESCE(location,''), COALESCE(steps,'')
		 FROM guide_item WHERE apartment_id = $1 ORDER BY sort_order ASC, id ASC LIMIT 50`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cards []map[string]any
	for rows.Next() {
		var id int64
		var kind, title, state, loc, steps string
		if err := rows.Scan(&id, &kind, &title, &state, &loc, &steps); err != nil {
			return nil, err
		}
		cards = append(cards, map[string]any{
			"card_id": id, "kind": kind, "title": clipRunes(title, 80), "state": state,
			"location": clipRunes(loc, 120), "steps": clipRunes(steps, 260),
		})
	}
	return map[string]any{
		"property_id": pid, "property_name": aptName, "leon_enabled": leonOn == 1,
		"card_count": len(cards), "cards": cards, "url": fmt.Sprintf("/apartments/%d/leon", pid),
	}, rows.Err()
}
