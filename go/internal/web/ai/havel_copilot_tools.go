package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
)

// CopilotToolContext carries the authenticated workspace scope for every tool call.
type CopilotToolContext struct {
	Pool       *pgxpool.Pool
	OwnerID    int64
	Lang       string
	Today      time.Time
	Now        time.Time
	PublicBase string
	ThreadID   *int64
	Store      CopilotStore
	// Proposed captures any Action Plan created during this turn.
	Proposed *HavelActionProposal
}

// HavelCopilotTools returns the full Tier-0 read + action-proposal tool catalog.
func HavelCopilotTools() []aigateway.ToolDef {
	return []aigateway.ToolDef{
		{
			Name:        "list_properties",
			Description: "List all rental properties owned by the host, including city, active status, calendar feeds, smart lock status, stay-fee rate, and guest link readiness.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"include_archived":{"type":"boolean"}}}`),
		},
		{
			Name:        "search_stays",
			Description: "Search and filter the host's stays (reservations) by property, date range, status, or keyword. Returns operational summaries (no raw passport/ID numbers).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"},"date_from":{"type":"string","description":"YYYY-MM-DD"},"date_to":{"type":"string","description":"YYYY-MM-DD"},"status":{"type":"string","enum":["active","cancelled","all"]},"query":{"type":"string"},"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "get_stay_detail",
			Description: "Inspect full operational detail of one stay: dates, guest registration progress, UbyPort police filing state, invoice status, cleaning events, and door code state.",
			Parameters:  json.RawMessage(`{"type":"object","required":["reservation_id"],"properties":{"reservation_id":{"type":"integer"}}}`),
		},
		{
			Name:        "list_invoices",
			Description: "List the host's invoices with optional filters (property, stay, unpaid only).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"},"reservation_id":{"type":"integer"},"unpaid_only":{"type":"boolean"},"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "get_invoice_readiness",
			Description: "Check whether a stay is ready for a draft invoice: returns legal entities, whether an invoice already exists, last accommodation price hint for the property, and lead guest display name.",
			Parameters:  json.RawMessage(`{"type":"object","required":["reservation_id"],"properties":{"reservation_id":{"type":"integer"}}}`),
		},
		{
			Name:        "list_cleaning",
			Description: "List scheduled cleaning events by property and optional date range.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"},"date_from":{"type":"string"},"date_to":{"type":"string"},"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "get_stay_fees_summary",
			Description: "Get municipal stay-fee rates per property and recent stay-fee filing periods (due amount, liable days, sent/paid status).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"}}}`),
		},
		{
			Name:        "list_alerts",
			Description: "List active unresolved workspace alerts (police filing failures, stale calendars, incomplete guest registrations, overdue items).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		},
		{
			Name:        "get_calendar_status",
			Description: "Inspect connected iCal calendar feeds (Airbnb, Booking.com) per property, last sync time, and any sync errors.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"property_id":{"type":"integer"}}}`),
		},
		{
			Name:        "get_door_codes",
			Description: "Check TTLock door code status for a stay or property (state, validity window, last error). Never returns raw PINs.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"reservation_id":{"type":"integer"},"property_id":{"type":"integer"}}}`),
		},
		{
			Name:        "search_guide",
			Description: "Search UbyHost's official guide for how-to steps, rules, and explanations.",
			Parameters:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string"}}}`),
		},
		LeonCopilotTools()[0],
		LeonCopilotTools()[1],
		{
			Name:        "propose_action_plan",
			Description: "Prepare a 1 to 4 step executable Action Plan Card for the host to review and confirm. Nothing executes until the host clicks Confirm. Allowed step types: Tier 1 (create_stay, update_stay, create_cleaning, dismiss_cleaning, prepare_invoice_draft, prepare_stay_fee_draft, sync_calendars, update_property_notes, resolve_alert, show_guest_link) and Tier 2 (cancel_stay, regenerate_pin, queue_door_code, revoke_door_code). To chain a newly created stay into a later step in the same plan, set reservation_id to \"from_step_1\". Exact params keys per step type: create_stay {property_id, date_from, date_to, summary (guest name), guests, guest_email, note}; update_stay {reservation_id, date_from, date_to, summary, guests, guest_email, note}; create_cleaning {property_id, date_from, start_time, end_time}; dismiss_cleaning {cleaning_id}; prepare_invoice_draft {reservation_id, stay_price, legal_entity_id, buyer_name, buyer_ico, buyer_email, note}; prepare_stay_fee_draft {period (YYYY-MM)}; sync_calendars {property_id (optional)}; update_property_notes {property_id, guide_url, checkin_hour, checkout_hour, door_code_early_hours, door_code_late_hours, door_code_buffer_hours}; resolve_alert {alert_id}; show_guest_link {property_id}; cancel_stay {reservation_id}; regenerate_pin {property_id}; queue_door_code {reservation_id}; revoke_door_code {reservation_id}. Dates are YYYY-MM-DD and date_to must be after date_from. Times are HH:MM. guests is 1 to 60. checkin_hour and checkout_hour are 0 to 23. door_code_early_hours (hours before check-in) and door_code_late_hours (hours after check-out) are 0 to 6. door_code_buffer_hours is a deprecated alias, 0 or 1, that fills whichever of early or late is not given.",
			Parameters:  json.RawMessage(`{"type":"object","required":["summary","steps"],"properties":{"summary":{"type":"string"},"steps":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","required":["type","params"],"properties":{"type":{"type":"string","enum":["create_stay","update_stay","create_cleaning","dismiss_cleaning","prepare_invoice_draft","prepare_stay_fee_draft","sync_calendars","update_property_notes","resolve_alert","show_guest_link","cancel_stay","regenerate_pin","queue_door_code","revoke_door_code"]},"params":{"type":"object","properties":{"property_id":{"type":"integer","description":"Property ID."},"reservation_id":{"type":"string","description":"Stay ID as an integer string, or \"from_step_1\" to chain from step 1."},"cleaning_id":{"type":"integer","description":"Cleaning event ID."},"alert_id":{"type":"integer","description":"Alert ID."},"legal_entity_id":{"type":"integer","description":"Legal entity ID for the invoice."},"date_from":{"type":"string","description":"YYYY-MM-DD. Check-in date for stays, date for cleanings."},"date_to":{"type":"string","description":"YYYY-MM-DD. Check-out date, after date_from."},"start_time":{"type":"string","description":"HH:MM"},"end_time":{"type":"string","description":"HH:MM"},"guests":{"type":"integer","description":"Guest count, 1 to 60."},"summary":{"type":"string","description":"Guest or stay label."},"guest_email":{"type":"string"},"note":{"type":"string"},"stay_price":{"type":"string","description":"Accommodation price in CZK."},"buyer_name":{"type":"string"},"buyer_ico":{"type":"string"},"buyer_email":{"type":"string"},"period":{"type":"string","description":"YYYY-MM"},"guide_url":{"type":"string"},"checkin_hour":{"type":"integer","description":"Check-in hour, 0 to 23."},"checkout_hour":{"type":"integer","description":"Check-out hour, 0 to 23."},"door_code_early_hours":{"type":"integer","description":"Hours before check-in, 0 to 6."},"door_code_late_hours":{"type":"integer","description":"Hours after check-out, 0 to 6."},"door_code_buffer_hours":{"type":"integer","description":"Deprecated alias, 0 or 1."}}}}}}}}`),
		},
	}
}

// ExecuteCopilotTool dispatches one model tool call strictly scoped to tc.OwnerID.
func ExecuteCopilotTool(ctx context.Context, tc *CopilotToolContext, call aigateway.ToolCall) aigateway.ToolResult {
	var args map[string]any
	if len(call.Arguments) > 0 {
		_ = json.Unmarshal(call.Arguments, &args)
	}
	if args == nil {
		args = map[string]any{}
	}
	var out any
	var err error
	switch call.Name {
	case "list_properties":
		out, err = toolListProperties(ctx, tc, args)
	case "search_stays":
		out, err = toolSearchStays(ctx, tc, args)
	case "get_stay_detail":
		out, err = toolGetStayDetail(ctx, tc, args)
	case "list_invoices":
		out, err = toolListInvoices(ctx, tc, args)
	case "get_invoice_readiness":
		out, err = toolGetInvoiceReadiness(ctx, tc, args)
	case "list_cleaning":
		out, err = toolListCleaning(ctx, tc, args)
	case "get_stay_fees_summary":
		out, err = toolGetStayFeesSummary(ctx, tc, args)
	case "list_alerts":
		out, err = toolListAlerts(ctx, tc, args)
	case "get_calendar_status":
		out, err = toolGetCalendarStatus(ctx, tc, args)
	case "get_door_codes":
		out, err = toolGetDoorCodes(ctx, tc, args)
	case "search_guide":
		out, err = toolSearchGuide(tc, args)
	case "propose_action_plan":
		out, err = toolProposeActionPlan(ctx, tc, args)
	default:
		if lout, handled, lerr := ExecuteLeonCopilotTool(ctx, tc, call.Name, args); handled {
			out, err = lout, lerr
		} else {
			return aigateway.ToolResult{ToolCallID: call.ID, Name: call.Name, Content: `{"error":"unknown_tool"}`, IsError: true}
		}
	}
	if err != nil {
		msg, _ := json.Marshal(map[string]any{"error": err.Error()})
		return aigateway.ToolResult{ToolCallID: call.ID, Name: call.Name, Content: string(msg), IsError: true}
	}
	raw, _ := json.Marshal(out)
	return aigateway.ToolResult{ToolCallID: call.ID, Name: call.Name, Content: string(raw)}
}

func toolListProperties(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	incArch, _ := args["include_archived"].(bool)
	q := `SELECT a.id, a.internal_name, COALESCE(a.addr_obec, ''), a.active, a.archived_at IS NOT NULL,
	             COALESCE(a.automation_mode, 'scheduled'),
	             COALESCE(a.permalink_token, '') <> '', COALESCE(a.permalink_pin, '') <> '',
	             COALESCE(a.stay_fee_rate_czk, 0),
	             (SELECT COUNT(*) FROM ical_feed f WHERE f.apartment_id = a.id AND f.active = 1),
	             COALESCE(a.lock_id, '') <> ''
	      FROM apartment a WHERE a.owner_user_id = $1`
	if !incArch {
		q += ` AND a.archived_at IS NULL`
	}
	q += ` ORDER BY a.internal_name ASC, a.id ASC LIMIT 50`
	rows, err := tc.Pool.Query(ctx, q, tc.OwnerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []map[string]any
	for rows.Next() {
		var id, active, feeRate, feeds int64
		var name, city, mode string
		var archived, hasLink, hasPin, hasLock bool
		if err := rows.Scan(&id, &name, &city, &active, &archived, &mode, &hasLink, &hasPin, &feeRate, &feeds, &hasLock); err != nil {
			return nil, err
		}
		list = append(list, map[string]any{
			"id": id, "name": name, "city": city, "active": active == 1, "archived": archived,
			"automation_mode": mode, "has_guest_link": hasLink, "has_pin": hasPin,
			"stay_fee_rate_czk": feeRate, "active_ical_feeds": feeds, "has_smart_lock": hasLock,
		})
	}
	return map[string]any{"count": len(list), "properties": list}, rows.Err()
}

func toolSearchStays(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	lim := argInt(args, "limit", 15, 1, 30)
	conds := []string{"a.owner_user_id = $1", "r.archived_at IS NULL"}
	qArgs := []any{tc.OwnerID}
	addArg := func(v any) string {
		qArgs = append(qArgs, v)
		return fmt.Sprintf("$%d", len(qArgs))
	}
	if pid, ok := argInt64(args, "property_id"); ok {
		conds = append(conds, "r.apartment_id = "+addArg(pid))
	}
	if df := argStr(args, "date_from"); df != "" {
		conds = append(conds, "substr(r.date_to, 1, 10) >= "+addArg(df))
	}
	if dt := argStr(args, "date_to"); dt != "" {
		conds = append(conds, "substr(r.date_from, 1, 10) <= "+addArg(dt))
	}
	status := argStr(args, "status")
	if status == "" {
		status = "active"
	}
	if status != "all" {
		conds = append(conds, "r.status = "+addArg(status))
	}
	if qStr := argStr(args, "query"); qStr != "" {
		pat := "%" + strings.ToLower(qStr) + "%"
		p := addArg(pat)
		conds = append(conds, fmt.Sprintf("(LOWER(COALESCE(r.summary,'')) LIKE %s OR LOWER(a.internal_name) LIKE %s OR LOWER(COALESCE(r.host_note,'')) LIKE %s)", p, p, p))
	}
	qArgs = append(qArgs, lim)
	sql := fmt.Sprintf(`SELECT r.id, r.apartment_id, a.internal_name, substr(r.date_from,1,10), substr(r.date_to,1,10),
	       r.status, r.source, COALESCE(r.summary, ''), COALESCE(r.expected_guests_override, r.declared_guests, 0),
	       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id),
	       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.submit_state IN ('reported','filed_manually')),
	       (SELECT COUNT(*) FROM guest g WHERE g.reservation_id = r.id AND g.submit_state IN ('failed','rejected')),
	       (SELECT COALESCE(MAX(i.id), 0) FROM invoice i WHERE i.reservation_id = r.id AND i.kind = 'invoice')
	FROM reservation r
	JOIN apartment a ON a.id = r.apartment_id
	WHERE %s
	ORDER BY r.date_from DESC, r.id DESC
	LIMIT $%d`, strings.Join(conds, " AND "), len(qArgs))
	rows, err := tc.Pool.Query(ctx, sql, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stays []map[string]any
	for rows.Next() {
		var id, aptID, expected, registered, reported, failed, invID int64
		var aptName, df, dt, st, src, summary string
		if err := rows.Scan(&id, &aptID, &aptName, &df, &dt, &st, &src, &summary, &expected, &registered, &reported, &failed, &invID); err != nil {
			return nil, err
		}
		stays = append(stays, map[string]any{
			"reservation_id": id, "property_id": aptID, "property_name": aptName,
			"date_from": df, "date_to": dt, "nights": calcNights(df, dt),
			"status": st, "source": src, "summary": clipRunes(summary, 80),
			"expected_guests": expected, "registered_guests": registered,
			"reported_guests": reported, "failed_guests": failed,
			"has_invoice": invID > 0, "invoice_id": invID,
			"url": fmt.Sprintf("/reservations/%d", id),
		})
	}
	return map[string]any{"count": len(stays), "stays": stays}, rows.Err()
}

func toolGetStayDetail(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	rid, ok := argInt64(args, "reservation_id")
	if !ok {
		return nil, fmt.Errorf("reservation_id is required")
	}
	var aptID, expected int64
	var aptName, df, dt, st, src, summary, guestEmail, hostNote string
	err := tc.Pool.QueryRow(ctx,
		`SELECT r.apartment_id, a.internal_name, substr(r.date_from,1,10), substr(r.date_to,1,10),
		        r.status, r.source, COALESCE(r.summary,''), COALESCE(r.expected_guests_override, r.declared_guests, 0),
		        COALESCE(r.guest_email,''), COALESCE(r.host_note,'')
		 FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		 WHERE r.id = $1 AND a.owner_user_id = $2`, rid, tc.OwnerID,
	).Scan(&aptID, &aptName, &df, &dt, &st, &src, &summary, &expected, &guestEmail, &hostNote)
	if err != nil {
		return nil, fmt.Errorf("stay not found")
	}
	var regTotal, reported, failed, foreignCount int64
	_ = tc.Pool.QueryRow(ctx,
		`SELECT COUNT(*),
		        COUNT(*) FILTER (WHERE submit_state IN ('reported','filed_manually')),
		        COUNT(*) FILTER (WHERE submit_state IN ('failed','rejected')),
		        COUNT(*) FILTER (WHERE COALESCE(citizenship,'') NOT IN ('', 'CZE', 'CZ'))
		 FROM guest WHERE reservation_id = $1`, rid,
	).Scan(&regTotal, &reported, &failed, &foreignCount)

	var invID int64
	var invNum string
	_ = tc.Pool.QueryRow(ctx,
		`SELECT id, number FROM invoice WHERE reservation_id = $1 AND owner_user_id = $2 AND kind = 'invoice' ORDER BY id DESC LIMIT 1`,
		rid, tc.OwnerID,
	).Scan(&invID, &invNum)

	var dcState, dcFrom, dcTo, dcErr string
	_ = tc.Pool.QueryRow(ctx,
		`SELECT state, COALESCE(valid_from,''), COALESCE(valid_to,''), COALESCE(last_error,'')
		 FROM door_code WHERE reservation_id = $1 ORDER BY id DESC LIMIT 1`, rid,
	).Scan(&dcState, &dcFrom, &dcTo, &dcErr)

	var cleanCount int64
	_ = tc.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cleaning_event WHERE source_reservation_id = $1 AND state = 'scheduled'`, rid,
	).Scan(&cleanCount)

	return map[string]any{
		"reservation_id": rid, "property_id": aptID, "property_name": aptName,
		"date_from": df, "date_to": dt, "nights": calcNights(df, dt),
		"status": st, "source": src, "summary": clipRunes(summary, 100),
		"expected_guests": expected, "registered_guests": regTotal,
		"foreign_guests": foreignCount, "reported_guests": reported, "failed_guests": failed,
		"has_guest_email": guestEmail != "", "host_note": clipRunes(hostNote, 160),
		"invoice":             map[string]any{"exists": invID > 0, "id": invID, "number": invNum},
		"door_code":           map[string]any{"state": dcState, "valid_from": dcFrom, "valid_to": dcTo, "last_error": clipRunes(dcErr, 120)},
		"scheduled_cleanings": cleanCount,
		"url":                 fmt.Sprintf("/reservations/%d", rid),
	}, nil
}

func toolListInvoices(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	lim := argInt(args, "limit", 15, 1, 30)
	conds := []string{"i.owner_user_id = $1"}
	qArgs := []any{tc.OwnerID}
	addArg := func(v any) string {
		qArgs = append(qArgs, v)
		return fmt.Sprintf("$%d", len(qArgs))
	}
	if pid, ok := argInt64(args, "property_id"); ok {
		conds = append(conds, "i.apartment_id = "+addArg(pid))
	}
	if rid, ok := argInt64(args, "reservation_id"); ok {
		conds = append(conds, "i.reservation_id = "+addArg(rid))
	}
	if unpaid, _ := args["unpaid_only"].(bool); unpaid {
		conds = append(conds, "(i.paid_on IS NULL OR i.paid_on = '')")
	}
	qArgs = append(qArgs, lim)
	sql := fmt.Sprintf(`SELECT i.id, i.number, i.kind, i.issue_date, COALESCE(i.due_date,''), COALESCE(i.paid_on,''),
	       i.currency, i.total_haler, COALESCE(i.buyer_name,''), COALESCE(i.reservation_id, 0), COALESCE(a.internal_name,'')
	FROM invoice i LEFT JOIN apartment a ON a.id = i.apartment_id
	WHERE %s ORDER BY i.issue_date DESC, i.id DESC LIMIT $%d`, strings.Join(conds, " AND "), len(qArgs))
	rows, err := tc.Pool.Query(ctx, sql, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []map[string]any
	for rows.Next() {
		var id, totalHaler, rid int64
		var num, kind, issueDate, dueDate, paidOn, cur, buyer, aptName string
		if err := rows.Scan(&id, &num, &kind, &issueDate, &dueDate, &paidOn, &cur, &totalHaler, &buyer, &rid, &aptName); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"invoice_id": id, "number": num, "kind": kind, "issue_date": issueDate,
			"due_date": dueDate, "paid": paidOn != "", "paid_on": paidOn,
			"total": float64(totalHaler) / 100.0, "currency": cur,
			"buyer_name": clipRunes(buyer, 60), "reservation_id": rid, "property_name": aptName,
			"url": fmt.Sprintf("/invoices/%d", id),
		})
	}
	return map[string]any{"count": len(items), "invoices": items}, rows.Err()
}

func toolGetInvoiceReadiness(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	rid, ok := argInt64(args, "reservation_id")
	if !ok {
		return nil, fmt.Errorf("reservation_id is required")
	}
	var aptID int64
	var entityID *int64
	var aptName, df, dt, st, src, guestEmail string
	err := tc.Pool.QueryRow(ctx,
		`SELECT r.apartment_id, a.internal_name, a.legal_entity_id, substr(r.date_from,1,10), substr(r.date_to,1,10),
		        r.status, r.source, COALESCE(r.guest_email,'')
		 FROM reservation r JOIN apartment a ON a.id = r.apartment_id
		 WHERE r.id = $1 AND a.owner_user_id = $2`, rid, tc.OwnerID,
	).Scan(&aptID, &aptName, &entityID, &df, &dt, &st, &src, &guestEmail)
	if err != nil {
		return nil, fmt.Errorf("stay not found")
	}
	var existingID int64
	var existingNum string
	_ = tc.Pool.QueryRow(ctx,
		`SELECT id, number FROM invoice WHERE reservation_id = $1 AND owner_user_id = $2 AND kind = 'invoice' ORDER BY id DESC LIMIT 1`,
		rid, tc.OwnerID,
	).Scan(&existingID, &existingNum)

	entRows, err := tc.Pool.Query(ctx,
		`SELECT id, name, COALESCE(vat_status, 'non_payer') FROM legal_entity WHERE owner_user_id = $1 ORDER BY id ASC`, tc.OwnerID)
	if err != nil {
		return nil, err
	}
	defer entRows.Close()
	var entities []map[string]any
	for entRows.Next() {
		var eid int64
		var ename, vat string
		if err := entRows.Scan(&eid, &ename, &vat); err == nil {
			entities = append(entities, map[string]any{"id": eid, "name": ename, "vat_status": vat, "default_for_property": entityID != nil && *entityID == eid})
		}
	}

	var lastHaler int64
	_ = tc.Pool.QueryRow(ctx,
		`SELECT ii.gross_haler FROM invoice_item ii JOIN invoice i ON i.id = ii.invoice_id
		 WHERE i.owner_user_id = $1 AND i.apartment_id = $2 AND ii.kind = 'accommodation'
		 ORDER BY i.id DESC, ii.position ASC LIMIT 1`, tc.OwnerID, aptID,
	).Scan(&lastHaler)

	var leadFirst, leadLast string
	_ = tc.Pool.QueryRow(ctx,
		`SELECT COALESCE(first_name,''), COALESCE(last_name,'') FROM guest WHERE reservation_id = $1 ORDER BY id ASC LIMIT 1`, rid,
	).Scan(&leadFirst, &leadLast)
	leadName := strings.TrimSpace(leadFirst + " " + leadLast)

	return map[string]any{
		"reservation_id": rid, "property_id": aptID, "property_name": aptName,
		"date_from": df, "date_to": dt, "nights": calcNights(df, dt),
		"status": st, "source": src,
		"already_invoiced": existingID > 0, "existing_invoice_id": existingID, "existing_invoice_number": existingNum,
		"legal_entities":               entities,
		"last_accommodation_price_czk": float64(lastHaler) / 100.0,
		"lead_guest_name":              leadName,
		"has_guest_email":              guestEmail != "",
		"draft_url":                    fmt.Sprintf("/invoices/new?reservation_id=%d", rid),
	}, nil
}

func toolListCleaning(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	lim := argInt(args, "limit", 15, 1, 30)
	conds := []string{"a.owner_user_id = $1", "c.state = 'scheduled'"}
	qArgs := []any{tc.OwnerID}
	addArg := func(v any) string {
		qArgs = append(qArgs, v)
		return fmt.Sprintf("$%d", len(qArgs))
	}
	if pid, ok := argInt64(args, "property_id"); ok {
		conds = append(conds, "c.apartment_id = "+addArg(pid))
	}
	df := argStr(args, "date_from")
	if df == "" {
		df = tc.Today.Format("2006-01-02")
	}
	conds = append(conds, "c.scheduled_date >= "+addArg(df))
	if dt := argStr(args, "date_to"); dt != "" {
		conds = append(conds, "c.scheduled_date <= "+addArg(dt))
	}
	qArgs = append(qArgs, lim)
	sql := fmt.Sprintf(`SELECT c.id, c.apartment_id, a.internal_name, c.scheduled_date, COALESCE(c.start_time,''), COALESCE(c.end_time,''), COALESCE(c.source_reservation_id, 0)
	FROM cleaning_event c JOIN apartment a ON a.id = c.apartment_id
	WHERE %s ORDER BY c.scheduled_date ASC, c.start_time ASC LIMIT $%d`, strings.Join(conds, " AND "), len(qArgs))
	rows, err := tc.Pool.Query(ctx, sql, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []map[string]any
	for rows.Next() {
		var id, aptID, rid int64
		var aptName, d, st, et string
		if err := rows.Scan(&id, &aptID, &aptName, &d, &st, &et, &rid); err != nil {
			return nil, err
		}
		events = append(events, map[string]any{
			"cleaning_id": id, "property_id": aptID, "property_name": aptName,
			"date": d, "start_time": st, "end_time": et, "reservation_id": rid,
		})
	}
	return map[string]any{"count": len(events), "events": events}, rows.Err()
}

func toolGetStayFeesSummary(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	conds := []string{"a.owner_user_id = $1", "f.superseded_at IS NULL"}
	qArgs := []any{tc.OwnerID}
	if pid, ok := argInt64(args, "property_id"); ok {
		qArgs = append(qArgs, pid)
		conds = append(conds, fmt.Sprintf("f.apartment_id = $%d", len(qArgs)))
	}
	sql := fmt.Sprintf(`SELECT f.id, f.apartment_id, a.internal_name, f.period_key, f.cadence, f.rate_czk,
	       f.liable_days, f.exempt_days, f.total_due_czk, COALESCE(f.sent_at,''), COALESCE(f.paid_at,'')
	FROM stay_fee_filing f JOIN apartment a ON a.id = f.apartment_id
	WHERE %s ORDER BY f.period_key DESC, f.id DESC LIMIT 20`, strings.Join(conds, " AND "))
	rows, err := tc.Pool.Query(ctx, sql, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var filings []map[string]any
	for rows.Next() {
		var id, aptID, rate, liable, exempt, due int64
		var aptName, period, cadence, sentAt, paidAt string
		if err := rows.Scan(&id, &aptID, &aptName, &period, &cadence, &rate, &liable, &exempt, &due, &sentAt, &paidAt); err != nil {
			return nil, err
		}
		filings = append(filings, map[string]any{
			"filing_id": id, "property_id": aptID, "property_name": aptName,
			"period": period, "cadence": cadence, "rate_czk": rate,
			"liable_days": liable, "exempt_days": exempt, "total_due_czk": due,
			"sent": sentAt != "", "paid": paidAt != "",
		})
	}
	return map[string]any{"count": len(filings), "filings": filings, "url": "/stay-fees"}, rows.Err()
}

func toolListAlerts(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	lim := argInt(args, "limit", 15, 1, 25)
	rows, err := tc.Pool.Query(ctx,
		`SELECT al.id, al.level, al.kind, COALESCE(a.internal_name,''), COALESCE(al.reservation_id, 0), al.message, al.created_at
		 FROM alert al LEFT JOIN apartment a ON a.id = al.apartment_id
		 WHERE al.owner_user_id = $1 AND al.resolved_at IS NULL AND al.user_dismissed = 0
		 ORDER BY CASE al.level WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END, al.id DESC
		 LIMIT $2`, tc.OwnerID, lim,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var alerts []map[string]any
	for rows.Next() {
		var id, rid int64
		var level, kind, aptName, msg, created string
		if err := rows.Scan(&id, &level, &kind, &aptName, &rid, &msg, &created); err != nil {
			return nil, err
		}
		alerts = append(alerts, map[string]any{
			"alert_id": id, "level": level, "kind": kind, "property_name": aptName,
			"reservation_id": rid, "message": clipRunes(msg, 160), "created_at": created,
		})
	}
	return map[string]any{"count": len(alerts), "alerts": alerts}, rows.Err()
}

func toolGetCalendarStatus(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	conds := []string{"a.owner_user_id = $1", "a.archived_at IS NULL"}
	qArgs := []any{tc.OwnerID}
	if pid, ok := argInt64(args, "property_id"); ok {
		qArgs = append(qArgs, pid)
		conds = append(conds, fmt.Sprintf("f.apartment_id = $%d", len(qArgs)))
	}
	rows, err := tc.Pool.Query(ctx,
		fmt.Sprintf(`SELECT f.id, f.apartment_id, a.internal_name, f.active, COALESCE(f.last_sync_at,''), COALESCE(f.last_status,'')
		 FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id
		 WHERE %s ORDER BY a.internal_name ASC, f.id ASC LIMIT 30`, strings.Join(conds, " AND ")), qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var feeds []map[string]any
	for rows.Next() {
		var id, aptID, active int64
		var aptName, lastSync, lastStatus string
		if err := rows.Scan(&id, &aptID, &aptName, &active, &lastSync, &lastStatus); err != nil {
			return nil, err
		}
		feeds = append(feeds, map[string]any{
			"feed_id": id, "property_id": aptID, "property_name": aptName,
			"active": active == 1, "last_sync_at": lastSync, "last_status": clipRunes(lastStatus, 100),
		})
	}
	return map[string]any{"count": len(feeds), "feeds": feeds}, rows.Err()
}

func toolGetDoorCodes(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	conds := []string{"a.owner_user_id = $1"}
	qArgs := []any{tc.OwnerID}
	if rid, ok := argInt64(args, "reservation_id"); ok {
		qArgs = append(qArgs, rid)
		conds = append(conds, fmt.Sprintf("dc.reservation_id = $%d", len(qArgs)))
	}
	if pid, ok := argInt64(args, "property_id"); ok {
		qArgs = append(qArgs, pid)
		conds = append(conds, fmt.Sprintf("dc.apartment_id = $%d", len(qArgs)))
	}
	rows, err := tc.Pool.Query(ctx,
		fmt.Sprintf(`SELECT dc.id, dc.reservation_id, dc.apartment_id, a.internal_name, dc.state,
		        COALESCE(dc.valid_from,''), COALESCE(dc.valid_to,''), COALESCE(dc.last_error,'')
		 FROM door_code dc JOIN apartment a ON a.id = dc.apartment_id
		 WHERE %s ORDER BY dc.id DESC LIMIT 15`, strings.Join(conds, " AND ")), qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var codes []map[string]any
	for rows.Next() {
		var id, rid, aptID int64
		var aptName, state, vf, vt, lerr string
		if err := rows.Scan(&id, &rid, &aptID, &aptName, &state, &vf, &vt, &lerr); err != nil {
			return nil, err
		}
		codes = append(codes, map[string]any{
			"door_code_id": id, "reservation_id": rid, "property_id": aptID, "property_name": aptName,
			"state": state, "valid_from": vf, "valid_to": vt, "last_error": clipRunes(lerr, 120),
		})
	}
	return map[string]any{"count": len(codes), "door_codes": codes}, rows.Err()
}

func toolSearchGuide(tc *CopilotToolContext, args map[string]any) (any, error) {
	q := strings.ToLower(strings.TrimSpace(argStr(args, "query")))
	if q == "" {
		return map[string]any{"matches": []any{}}, nil
	}
	words := strings.Fields(q)
	lang := tc.Lang
	if lang != "cs" && lang != "en" && lang != "vi" {
		lang = "en"
	}
	type hit struct {
		key   string
		text  string
		score int
	}
	var hits []hit
	for _, k := range havelGuideOrder {
		text := havelGuideText(lang, k)
		low := strings.ToLower(k + " " + text)
		score := 0
		for _, w := range words {
			if len(w) >= 2 && strings.Contains(low, w) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{key: k, text: clipRunes(text, 400), score: score})
		}
	}
	// Pick top 4 highest-scoring entries.
	var matches []map[string]any
	for i := 0; i < len(hits) && len(matches) < 4; i++ {
		best := i
		for j := i + 1; j < len(hits); j++ {
			if hits[j].score > hits[best].score {
				best = j
			}
		}
		hits[i], hits[best] = hits[best], hits[i]
		matches = append(matches, map[string]any{"key": hits[i].key, "text": hits[i].text})
	}
	return map[string]any{"matches": matches}, nil
}

func calcNights(from, to string) int {
	a, err1 := time.Parse("2006-01-02", from)
	b, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil {
		return 0
	}
	n := int(b.Sub(a).Hours() / 24)
	if n < 0 {
		return 0
	}
	return n
}

func argStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

func argInt64(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case string:
		var i int64
		_, err := fmt.Sscanf(strings.TrimSpace(n), "%d", &i)
		return i, err == nil && i > 0
	}
	return 0, false
}

func argInt(m map[string]any, key string, def, minV, maxV int) int {
	n, ok := argInt64(m, key)
	if !ok {
		return def
	}
	v := int(n)
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
