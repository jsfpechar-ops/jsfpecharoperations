package ai

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/doorcodes"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ical"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/trustladder"
)

// Tier-3 operations are hard-blocked at the Go execution boundary regardless
// of prompt output.
var havelBlockedActions = map[string]string{
	"file_ubyport":        "UbyPort police filing must be confirmed directly on the stay or reports page.",
	"submit_ubyport":      "UbyPort police filing must be confirmed directly on the stay or reports page.",
	"issue_invoice":       "Invoices always open as a draft for your final review before issuing.",
	"finalize_stay_fee":   "Stay-fee reports open as a draft for your final review before finalizing.",
	"delete_account":      "Account deletion must be confirmed in Settings.",
	"change_password":     "Password and security changes must be made in Settings.",
	"read_guest_passport": "Raw guest passport and ID numbers are never exposed to Havel.",
}

var havelStepTiers = map[string]int{
	"create_stay":            1,
	"update_stay":            1,
	"create_cleaning":        1,
	"dismiss_cleaning":       1,
	"prepare_invoice_draft":  1,
	"prepare_stay_fee_draft": 1,
	"sync_calendars":         1,
	"update_property_notes":  1,
	"resolve_alert":          1,
	"show_guest_link":        1,
	"cancel_stay":            2,
	"regenerate_pin":         2,
	"queue_door_code":        2,
	"revoke_door_code":       2,
}

func toolProposeActionPlan(ctx context.Context, tc *CopilotToolContext, args map[string]any) (any, error) {
	summary := clipRunes(argStr(args, "summary"), 200)
	rawSteps, _ := args["steps"].([]any)
	if len(rawSteps) == 0 || len(rawSteps) > 4 {
		return nil, fmt.Errorf("action plan must contain between 1 and 4 steps")
	}

	var steps []HavelProposalStep
	maxTier := 1
	for _, item := range rawSteps {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid step object")
		}
		typ := argStr(obj, "type")
		if reason, blocked := havelBlockedActions[typ]; blocked {
			return nil, fmt.Errorf("%s", reason)
		}
		tier, allowed := havelStepTiers[typ]
		if !allowed {
			return nil, fmt.Errorf("unsupported action type: %s", typ)
		}
		if tier > maxTier {
			maxTier = tier
		}
		params, _ := obj["params"].(map[string]any)
		if params == nil {
			params = map[string]any{}
		}
		step, err := prepareProposalStep(ctx, tc, typ, tier, params)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	if summary == "" {
		summary = steps[0].Title
	}
	proposal, err := tc.Store.SaveProposal(ctx, HavelActionProposal{
		ThreadID:    tc.ThreadID,
		OwnerUserID: tc.OwnerID,
		Tier:        maxTier,
		Summary:     summary,
		Steps:       steps,
	}, tc.Now)
	if err != nil {
		return nil, err
	}
	tc.Proposed = &proposal
	return map[string]any{
		"proposal_id": proposal.ID,
		"tier":        proposal.Tier,
		"step_count":  len(proposal.Steps),
		"status":      "pending_host_confirmation",
		"note":        "Tell the host to review the action card below and click Confirm. Nothing has changed yet.",
	}, nil
}

func prepareProposalStep(ctx context.Context, tc *CopilotToolContext, typ string, tier int, params map[string]any) (HavelProposalStep, error) {
	step := HavelProposalStep{Type: typ, Tier: tier, Params: params, Danger: tier == 2}

	loadOwnedProp := func() (int64, string, error) {
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return 0, "", fmt.Errorf("property_id is required for %s", typ)
		}
		var name string
		err := tc.Pool.QueryRow(ctx,
			`SELECT internal_name FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
			pid, tc.OwnerID,
		).Scan(&name)
		if err != nil {
			return 0, "", fmt.Errorf("property %d not found or archived", pid)
		}
		return pid, name, nil
	}

	switch typ {
	case "create_stay":
		pid, name, err := loadOwnedProp()
		if err != nil {
			return step, err
		}
		df, dt := argStr(params, "date_from"), argStr(params, "date_to")
		if calcNights(df, dt) < 1 {
			return step, fmt.Errorf("date_to must be after date_from (YYYY-MM-DD)")
		}
		var ov int64
		_ = tc.Pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM reservation WHERE apartment_id = $1 AND status <> 'cancelled' AND archived_at IS NULL AND substr(date_from,1,10) < $3 AND substr(date_to,1,10) > $2`,
			pid, df, dt,
		).Scan(&ov)
		step.Overlap = ov > 0
		step.Title = fmt.Sprintf("Add stay at %s", name)
		step.Detail = fmt.Sprintf("%s to %s (%d nights)", df, dt, calcNights(df, dt))
		step.Editable = []HavelField{
			{Name: "date_from", Label: "Check-in", Type: "date", Value: df},
			{Name: "date_to", Label: "Check-out", Type: "date", Value: dt},
			{Name: "guests", Label: "Guests", Type: "number", Value: argStr(params, "guests"), Min: 1, Max: 60},
			{Name: "guest_email", Label: "Guest email", Type: "email", Value: argStr(params, "guest_email")},
			{Name: "note", Label: "Host note", Type: "text", Value: argStr(params, "note")},
		}
	case "update_stay":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return step, fmt.Errorf("reservation_id is required for update_stay")
		}
		var aptName string
		if err := tc.Pool.QueryRow(ctx,
			`SELECT a.internal_name FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1 AND a.owner_user_id = $2`,
			rid, tc.OwnerID,
		).Scan(&aptName); err != nil {
			return step, fmt.Errorf("stay %d not found", rid)
		}
		step.Title = fmt.Sprintf("Update stay #%d (%s)", rid, aptName)
		step.Detail = summariseChangedFields(params, "date_from", "date_to", "guests", "guest_email", "note")
	case "create_cleaning":
		_, name, err := loadOwnedProp()
		if err != nil {
			return step, err
		}
		df := argStr(params, "date_from")
		if _, err := time.Parse("2006-01-02", df); err != nil {
			return step, fmt.Errorf("valid date_from (YYYY-MM-DD) is required for create_cleaning")
		}
		step.Title = fmt.Sprintf("Schedule cleaning at %s", name)
		step.Detail = df
		if st := argStr(params, "start_time"); st != "" {
			step.Detail += " " + st
			if et := argStr(params, "end_time"); et != "" {
				step.Detail += "-" + et
			}
		}
		step.Editable = []HavelField{
			{Name: "date_from", Label: "Date", Type: "date", Value: df},
			{Name: "start_time", Label: "Start", Type: "time", Value: argStr(params, "start_time")},
			{Name: "end_time", Label: "End", Type: "time", Value: argStr(params, "end_time")},
		}
	case "dismiss_cleaning":
		cid, ok := argInt64(params, "cleaning_id")
		if !ok {
			return step, fmt.Errorf("cleaning_id is required")
		}
		var aptName, dt string
		if err := tc.Pool.QueryRow(ctx,
			`SELECT a.internal_name, c.scheduled_date FROM cleaning_event c JOIN apartment a ON a.id = c.apartment_id WHERE c.id = $1 AND a.owner_user_id = $2`,
			cid, tc.OwnerID,
		).Scan(&aptName, &dt); err != nil {
			return step, fmt.Errorf("cleaning %d not found", cid)
		}
		step.Title = fmt.Sprintf("Dismiss cleaning at %s", aptName)
		step.Detail = dt
	case "prepare_invoice_draft":
		ref := argStr(params, "reservation_id")
		if !strings.HasPrefix(ref, "from_step_") {
			rid, ok := argInt64(params, "reservation_id")
			if !ok {
				return step, fmt.Errorf("reservation_id is required for prepare_invoice_draft")
			}
			var aptName string
			if err := tc.Pool.QueryRow(ctx,
				`SELECT a.internal_name FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1 AND a.owner_user_id = $2`,
				rid, tc.OwnerID,
			).Scan(&aptName); err != nil {
				return step, fmt.Errorf("stay %d not found", rid)
			}
			step.Title = fmt.Sprintf("Prepare draft invoice for stay #%d (%s)", rid, aptName)
		} else {
			step.Title = "Prepare draft invoice for the new stay"
		}
		price := argStr(params, "stay_price")
		buyer := argStr(params, "buyer_name")
		parts := []string{}
		if price != "" {
			parts = append(parts, price+" CZK")
		}
		if buyer != "" {
			parts = append(parts, buyer)
		}
		parts = append(parts, "opens pre-filled draft for your review")
		step.Detail = strings.Join(parts, " · ")
		step.Editable = []HavelField{
			{Name: "stay_price", Label: "Accommodation price (CZK)", Type: "text", Value: price},
			{Name: "buyer_name", Label: "Buyer name", Type: "text", Value: buyer},
			{Name: "buyer_ico", Label: "Buyer ICO", Type: "text", Value: argStr(params, "buyer_ico")},
			{Name: "buyer_email", Label: "Buyer email", Type: "email", Value: argStr(params, "buyer_email")},
			{Name: "note", Label: "Invoice note", Type: "text", Value: argStr(params, "note")},
		}
	case "prepare_stay_fee_draft":
		step.Title = "Open stay-fee draft for review"
		step.Detail = argStr(params, "period")
		if step.Detail == "" {
			step.Detail = "Current period on Stay fees"
		}
	case "sync_calendars":
		step.Title = "Refresh connected calendars"
		step.Detail = "Sync all active Airbnb / Booking.com iCal feeds"
	case "update_property_notes":
		_, name, err := loadOwnedProp()
		if err != nil {
			return step, err
		}
		step.Title = fmt.Sprintf("Update operational notes on %s", name)
		step.Detail = summariseChangedFields(params, "guide_url", "checkin_hours", "door_code_buffer_hours")
	case "resolve_alert":
		aid, ok := argInt64(params, "alert_id")
		if !ok {
			return step, fmt.Errorf("alert_id is required")
		}
		step.Title = fmt.Sprintf("Dismiss alert #%d", aid)
	case "show_guest_link":
		_, name, err := loadOwnedProp()
		if err != nil {
			return step, err
		}
		step.Title = fmt.Sprintf("Show guest link and PIN for %s", name)
		step.Detail = "Loaded directly from your workspace"
	case "cancel_stay":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return step, fmt.Errorf("reservation_id is required")
		}
		var aptName, src string
		if err := tc.Pool.QueryRow(ctx,
			`SELECT a.internal_name, r.source FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1 AND a.owner_user_id = $2`,
			rid, tc.OwnerID,
		).Scan(&aptName, &src); err != nil {
			return step, fmt.Errorf("stay %d not found", rid)
		}
		step.Title = fmt.Sprintf("Cancel stay #%d (%s)", rid, aptName)
		step.Warning = "Cancelling marks this stay inactive, locks the guest form, and stops queued claim mail."
	case "regenerate_pin":
		_, name, err := loadOwnedProp()
		if err != nil {
			return step, err
		}
		step.Title = fmt.Sprintf("Create a new PIN for %s", name)
		step.Warning = "The old PIN stops working immediately, even for guests currently registering."
	case "queue_door_code":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return step, fmt.Errorf("reservation_id is required")
		}
		step.Title = fmt.Sprintf("Queue smart-lock door code for stay #%d", rid)
		step.Warning = "A physical access PIN will be scheduled on your connected lock for this stay."
	case "revoke_door_code":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return step, fmt.Errorf("reservation_id is required")
		}
		step.Title = fmt.Sprintf("Revoke door code for stay #%d", rid)
		step.Warning = "The guest's door PIN will stop working once revoked."
	}
	return step, nil
}

// ExecuteActionProposal executes all steps of a claimed Action Plan atomically
// per step, supporting cross-step chaining (e.g. from_step_1 -> invoice draft).
func ExecuteActionProposal(ctx context.Context, pool *pgxpool.Pool, ownerID int64, p *HavelActionProposal, overrides map[string]string, publicBase string, now time.Time) ([]HavelStepResult, string, bool) {
	return ExecuteActionProposalWithConfirm(ctx, pool, ownerID, p, overrides, publicBase, now, true)
}

// ExecuteActionProposalWithConfirm enforces the Property Trust Ladder gate
// before executing each step of an Action Plan.
func ExecuteActionProposalWithConfirm(ctx context.Context, pool *pgxpool.Pool, ownerID int64, p *HavelActionProposal, overrides map[string]string, publicBase string, now time.Time, explicitConfirm bool) ([]HavelStepResult, string, bool) {
	results := make([]HavelStepResult, 0, len(p.Steps))
	stepResIDs := map[int]int64{}
	navigateTo := ""
	allOK := true
	ts := copilotTS(now)

	for i, step := range p.Steps {
		params := mergeStepOverrides(step.Params, overrides, i)
		// Resolve cross-step reservation_id reference (e.g. "from_step_1").
		if ref := argStr(params, "reservation_id"); strings.HasPrefix(ref, "from_step_") {
			if n, err := strconv.Atoi(strings.TrimPrefix(ref, "from_step_")); err == nil && stepResIDs[n] > 0 {
				params["reservation_id"] = stepResIDs[n]
			}
		}

		propID, _ := argInt64(params, "property_id")
		if propID == 0 {
			propID, _ = argInt64(params, "apartment_id")
		}
		resID, _ := argInt64(params, "reservation_id")
		stepTier := p.Tier
		if stepTier <= 0 {
			stepTier = 1
		}
		if gate := trustladder.CheckActionGate(ctx, pool, trustladder.GateInput{
			OwnerID:         ownerID,
			ApartmentID:     propID,
			ReservationID:   resID,
			ActionType:      step.Type,
			Tier:            stepTier,
			ExplicitConfirm: explicitConfirm,
			Now:             now,
		}); !gate.Allowed {
			results = append(results, HavelStepResult{Type: step.Type, OK: false, Error: "trust_gate_blocked:" + gate.Reason})
			allOK = false
			break
		}
		res := executeOneStep(ctx, pool, ownerID, p.ID, step.Type, params, publicBase, ts)
		results = append(results, res)
		if !res.OK {
			allOK = false
			break
		}
		if rid, ok := res.Data["reservation_id"].(int64); ok && rid > 0 {
			stepResIDs[i+1] = rid
		}
		if res.NavigateTo != "" {
			navigateTo = res.NavigateTo
		}
	}
	return results, navigateTo, allOK
}

// newGuestPermalinkPIN matches properties.newPermalinkPIN / auth.new_permalink_pin:
// six ASCII digits, including leading zeros. Four-digit PINs are refused at the
// guest gate (pattern [0-9]{6}) and are rotated on startup.
func newGuestPermalinkPIN() (string, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", v.Int64()), nil
}

func executeOneStep(ctx context.Context, pool *pgxpool.Pool, ownerID int64, proposalID, typ string, params map[string]any, publicBase, ts string) HavelStepResult {
	fail := func(msg string) HavelStepResult { return HavelStepResult{Type: typ, OK: false, Error: msg} }

	switch typ {
	case "create_stay":
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return fail("missing property_id")
		}
		var aptName string
		if err := pool.QueryRow(ctx, `SELECT internal_name FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`, pid, ownerID).Scan(&aptName); err != nil {
			return fail("property not found")
		}
		df, dt := argStr(params, "date_from"), argStr(params, "date_to")
		if calcNights(df, dt) < 1 {
			return fail("invalid dates")
		}
		var guests *int64
		if g, ok := argInt64(params, "guests"); ok && g >= 1 && g <= 60 {
			guests = &g
		}
		uid := "havel-" + randomProposalID()
		var rid int64
		err := pool.QueryRow(ctx,
			`INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, declared_guests, guest_email, host_note, status, created_at, updated_at)
			 VALUES ($1, 'manual', $2, $3, $4, $5, $6, NULLIF($7,''), NULLIF($8,''), 'active', $9, $9) RETURNING id`,
			pid, uid, df, dt, argStr(params, "summary"), guests, argStr(params, "guest_email"), argStr(params, "note"), ts,
		).Scan(&rid)
		if err != nil {
			return fail("could not save stay")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_create_stay", fmt.Sprintf("reservation=%d property=%d", rid, pid), ts)
		maybeStartClaimAfterCreateStay(ctx, pool, ownerID, rid, pid, aptName, argStr(params, "guest_email"), guests, ts)
		u := fmt.Sprintf("/reservations/%d", rid)
		return HavelStepResult{
			Type: typ, OK: true, Label: fmt.Sprintf("Stay #%d created at %s", rid, aptName),
			Detail: fmt.Sprintf("%s to %s", df, dt), URL: u, NavigateTo: u,
			Data: map[string]any{"reservation_id": rid},
		}

	case "update_stay":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return fail("missing reservation_id")
		}
		var existing int64
		if err := pool.QueryRow(ctx, `SELECT r.id FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1 AND a.owner_user_id = $2`, rid, ownerID).Scan(&existing); err != nil {
			return fail("stay not found")
		}
		sets := []string{"updated_at = $2"}
		qArgs := []any{rid, ts}
		addSet := func(col string, val any) {
			qArgs = append(qArgs, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(qArgs)))
		}
		if df := argStr(params, "date_from"); df != "" {
			addSet("date_from", df)
		}
		if dt := argStr(params, "date_to"); dt != "" {
			addSet("date_to", dt)
		}
		if g, ok := argInt64(params, "guests"); ok && g >= 1 && g <= 60 {
			addSet("expected_guests_override", g)
		}
		if em := argStr(params, "guest_email"); em != "" {
			addSet("guest_email", em)
		}
		if note, exists := params["note"]; exists {
			addSet("host_note", strings.TrimSpace(fmt.Sprintf("%v", note)))
		}
		if _, err := pool.Exec(ctx, "UPDATE reservation SET "+strings.Join(sets, ", ")+" WHERE id = $1", qArgs...); err != nil {
			return fail("could not update stay")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_update_stay", fmt.Sprintf("reservation=%d", rid), ts)
		u := fmt.Sprintf("/reservations/%d", rid)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Stay #%d updated", rid), URL: u, NavigateTo: u, Data: map[string]any{"reservation_id": rid}}

	case "create_cleaning":
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return fail("missing property_id")
		}
		var aptName string
		if err := pool.QueryRow(ctx, `SELECT internal_name FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`, pid, ownerID).Scan(&aptName); err != nil {
			return fail("property not found")
		}
		df := argStr(params, "date_from")
		var cid int64
		if err := pool.QueryRow(ctx,
			`INSERT INTO cleaning_event (apartment_id, scheduled_date, start_time, end_time, state, created_at, updated_at)
			 VALUES ($1, $2, NULLIF($3,''), NULLIF($4,''), 'scheduled', $5, $5) RETURNING id`,
			pid, df, argStr(params, "start_time"), argStr(params, "end_time"), ts,
		).Scan(&cid); err != nil {
			return fail("could not schedule cleaning")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_create_cleaning", fmt.Sprintf("cleaning=%d property=%d", cid, pid), ts)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Cleaning scheduled at %s", aptName), Detail: df, URL: "/cleaning"}

	case "dismiss_cleaning":
		cid, ok := argInt64(params, "cleaning_id")
		if !ok {
			return fail("missing cleaning_id")
		}
		tag, err := pool.Exec(ctx,
			`UPDATE cleaning_event SET state = 'dismissed', updated_at = $3
			 WHERE id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)`, cid, ownerID, ts)
		if err != nil || tag.RowsAffected() == 0 {
			return fail("cleaning event not found")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_dismiss_cleaning", fmt.Sprintf("cleaning=%d", cid), ts)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Cleaning #%d dismissed", cid), URL: "/cleaning"}

	case "prepare_invoice_draft":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return fail("missing reservation_id")
		}
		var aptID int64
		if err := pool.QueryRow(ctx, `SELECT r.apartment_id FROM reservation r JOIN apartment a ON a.id = r.apartment_id WHERE r.id = $1 AND a.owner_user_id = $2`, rid, ownerID).Scan(&aptID); err != nil {
			return fail("stay not found")
		}
		q := url.Values{}
		q.Set("reservation_id", strconv.FormatInt(rid, 10))
		q.Set("havel_draft", proposalID)
		if eid, ok := argInt64(params, "legal_entity_id"); ok && eid > 0 {
			q.Set("entity", strconv.FormatInt(eid, 10))
		}
		draftURL := "/invoices/new?" + q.Encode()
		recordHavelAudit(ctx, pool, ownerID, "havel_prepare_invoice_draft", fmt.Sprintf("reservation=%d proposal=%s", rid, proposalID), ts)
		return HavelStepResult{
			Type: typ, OK: true, Label: fmt.Sprintf("Draft invoice ready for stay #%d", rid),
			Detail: "Pre-filled with your details. Review and click Issue when ready.",
			URL:    draftURL, NavigateTo: draftURL,
			Data: map[string]any{"reservation_id": rid, "draft_values": params},
		}

	case "prepare_stay_fee_draft":
		u := "/stay-fees"
		return HavelStepResult{Type: typ, OK: true, Label: "Stay-fee draft ready to review", URL: u, NavigateTo: u}

	case "sync_calendars":
		recordHavelAudit(ctx, pool, ownerID, "havel_sync_calendars", "requested", ts)
		return HavelStepResult{Type: typ, OK: true, Label: "Calendar sync queued", URL: "/apartments"}

	case "update_property_notes":
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return fail("missing property_id")
		}
		if gurl := argStr(params, "guide_url"); gurl != "" {
			if _, err := pool.Exec(ctx, `UPDATE apartment SET entry_code_guide_url = $3 WHERE id = $1 AND owner_user_id = $2`, pid, ownerID, gurl); err != nil {
				return fail("could not update property notes")
			}
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_update_property", fmt.Sprintf("property=%d", pid), ts)
		u := fmt.Sprintf("/apartments/%d", pid)
		return HavelStepResult{Type: typ, OK: true, Label: "Property settings updated", URL: u, NavigateTo: u}

	case "resolve_alert":
		aid, ok := argInt64(params, "alert_id")
		if !ok {
			return fail("missing alert_id")
		}
		tag, err := pool.Exec(ctx, `UPDATE alert SET user_dismissed = 1 WHERE id = $1 AND owner_user_id = $2`, aid, ownerID)
		if err != nil || tag.RowsAffected() == 0 {
			return fail("alert not found")
		}
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Alert #%d dismissed", aid), URL: "/"}

	case "show_guest_link":
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return fail("missing property_id")
		}
		var name, token, pin string
		if err := pool.QueryRow(ctx,
			`SELECT internal_name, COALESCE(permalink_token,''), COALESCE(permalink_pin,'')
			 FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`, pid, ownerID,
		).Scan(&name, &token, &pin); err != nil || token == "" {
			return fail("guest link not configured")
		}
		link := strings.TrimRight(publicBase, "/") + "/g/" + token
		detail := link
		if pin != "" {
			detail += " · PIN: " + pin
		}
		return HavelStepResult{
			Type: typ, OK: true, Label: fmt.Sprintf("Guest link for %s", name),
			Detail: detail, URL: fmt.Sprintf("/apartments/%d/guest-links", pid),
			Data: map[string]any{"link": link, "pin": pin},
		}

	case "cancel_stay":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return fail("missing reservation_id")
		}
		var owned int64
		if err := pool.QueryRow(ctx,
			`SELECT r.id FROM reservation r JOIN apartment a ON a.id = r.apartment_id
			 WHERE r.id = $1 AND a.owner_user_id = $2`, rid, ownerID,
		).Scan(&owned); err != nil {
			return fail("stay not found")
		}
		// Lock the guest form before flipping status, matching POST /reservations/{id}
		// (ical.ExpireOnCancel). Otherwise a cancelled stay keeps a live claim link
		// and queued claim mail, and auto-file skips the stay.
		if err := ical.ExpireOnCancel(ctx, pool, rid); err != nil {
			return fail("could not lock guest access")
		}
		tag, err := pool.Exec(ctx,
			`UPDATE reservation SET status = 'cancelled', updated_at = $3
			 WHERE id = $1 AND apartment_id IN (SELECT id FROM apartment WHERE owner_user_id = $2)`, rid, ownerID, ts)
		if err != nil || tag.RowsAffected() == 0 {
			return fail("stay not found")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_cancel_stay", fmt.Sprintf("reservation=%d", rid), ts)
		u := fmt.Sprintf("/reservations/%d", rid)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Stay #%d cancelled", rid), URL: u, NavigateTo: u}

	case "regenerate_pin":
		pid, ok := argInt64(params, "property_id")
		if !ok {
			return fail("missing property_id")
		}
		newPin, err := newGuestPermalinkPIN()
		if err != nil {
			return fail("could not generate PIN")
		}
		tag, err := pool.Exec(ctx, `UPDATE apartment SET permalink_pin = $3 WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`, pid, ownerID, newPin)
		if err != nil || tag.RowsAffected() == 0 {
			return fail("property not found")
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_regenerate_pin", fmt.Sprintf("property=%d", pid), ts)
		return HavelStepResult{
			Type: typ, OK: true, Label: "New guest PIN created",
			Detail: "New PIN: " + newPin, URL: fmt.Sprintf("/apartments/%d/guest-links", pid),
			Data: map[string]any{"pin": newPin},
		}

	case "queue_door_code":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return fail("missing reservation_id")
		}
		if err := doorcodes.QueuePending(ctx, pool, ownerID, rid, ts); err != nil {
			return fail(err.Error())
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_queue_door_code", fmt.Sprintf("reservation=%d", rid), ts)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Door code queued for stay #%d", rid), URL: fmt.Sprintf("/reservations/%d", rid)}

	case "revoke_door_code":
		rid, ok := argInt64(params, "reservation_id")
		if !ok {
			return fail("missing reservation_id")
		}
		if err := doorcodes.MarkRevoking(ctx, pool, ownerID, rid, ts); err != nil {
			return fail(err.Error())
		}
		recordHavelAudit(ctx, pool, ownerID, "havel_revoke_door_code", fmt.Sprintf("reservation=%d", rid), ts)
		return HavelStepResult{Type: typ, OK: true, Label: fmt.Sprintf("Door code revocation queued for stay #%d", rid), URL: fmt.Sprintf("/reservations/%d", rid)}
	}
	return fail("unsupported action")
}

func mergeStepOverrides(base map[string]any, overrides map[string]string, stepIdx int) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	prefix := fmt.Sprintf("step_%d_", stepIdx)
	for k, v := range overrides {
		if strings.HasPrefix(k, prefix) {
			field := strings.TrimPrefix(k, prefix)
			if strings.TrimSpace(v) != "" {
				out[field] = strings.TrimSpace(v)
			}
		} else if stepIdx == 0 && !strings.HasPrefix(k, "step_") && k != "_csrf" {
			if strings.TrimSpace(v) != "" {
				out[k] = strings.TrimSpace(v)
			}
		}
	}
	return out
}

func summariseChangedFields(params map[string]any, keys ...string) string {
	var parts []string
	for _, k := range keys {
		if v := argStr(params, k); v != "" {
			parts = append(parts, k+": "+clipRunes(v, 40))
		}
	}
	return strings.Join(parts, " · ")
}

func recordHavelAudit(ctx context.Context, pool *pgxpool.Pool, ownerID int64, action, detail, ts string) {
	if pool == nil {
		return
	}
	_, _ = pool.Exec(ctx,
		`INSERT INTO audit (at, actor, action, detail, owner_user_id) VALUES ($1, 'havel', $2, $3, $4)`,
		ts, action, detail, ownerID,
	)
}

// ExtractDraftPrefill returns the normalized invoice form values from a
// confirmed prepare_invoice_draft proposal (used by GET /invoices/new?havel_draft=...).
func ExtractDraftPrefill(ctx context.Context, pool *pgxpool.Pool, ownerID int64, proposalID string) map[string]string {
	if pool == nil || proposalID == "" {
		return nil
	}
	st := CopilotStore{Pool: pool}
	p, err := st.GetProposal(ctx, ownerID, proposalID)
	if err != nil || p == nil {
		return nil
	}
	var src map[string]any
	for _, r := range p.Results {
		if r.Type == "prepare_invoice_draft" && r.OK {
			if raw, ok := r.Data["draft_values"].(map[string]any); ok {
				src = raw
				break
			}
		}
	}
	if src == nil {
		for _, s := range p.Steps {
			if s.Type == "prepare_invoice_draft" {
				src = s.Params
				break
			}
		}
	}
	if src == nil {
		return nil
	}
	out := map[string]string{}
	for _, k := range []string{
		"stay_price", "stay_vat_rate", "buyer_kind", "buyer_name",
		"buyer_street", "buyer_city", "buyer_zip", "buyer_country",
		"buyer_ico", "buyer_dic", "buyer_email", "already_paid",
		"paid_via", "paid_via_custom", "due_date", "duzp", "note", "lang",
	} {
		if v := argStr(src, k); v != "" {
			out[k] = v
		}
	}
	return out
}

// MarshalProposalJSON encodes a proposal for SSE / HTTP responses.
func MarshalProposalJSON(p *HavelActionProposal) string {
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}
