package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/trustladder"
)

const havelConfirmCardType = "havel-action-confirm"

var (
	havelActionISODateRE  = regexp.MustCompile(`\b(20\d{2}-\d{2}-\d{2})\b`)
	havelActionISOMonthRE = regexp.MustCompile(`\b(20\d{2})-(\d{2})\b`)
	havelActionEmailRE    = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	havelActionGuestsRE   = regexp.MustCompile(`(?i)\b(\d{1,2})\s*(?:host[ůuíy]?|osob[ay]?|guests?|people|khách)\b`)
	havelActionDaysRE     = regexp.MustCompile(`(?i)\b(\d{1,2})\s*(?:dn[ůíiy]|days?|ngày)\b`)
)

// HavelActionIntent is a structured action intent parsed from a host message.
type HavelActionIntent struct {
	Kind        string
	DaysAhead   int
	Year        int
	Month       int
	ApartmentID int64
	StayInput   actions.CreateStayInput
}

// HavelQuickActionProposal is the result of ProposeHavelAction.
type HavelQuickActionProposal struct {
	Intent          string
	Text            string
	Card            *HavelCard
	Links           []HavelLink
	UpgradeRequired bool
}

func havelEnvTruthy(getenv func(string) string, key string) bool {
	if getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(getenv(key))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func havelIsProduction(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(getenv("UBYHOST_DEPLOYMENT")), "production")
}

// canUseHavelActionsEval evaluates entitlement for Agentic Havel actions:
//   - Active Max plan is always allowed.
//   - UBYHOST_HAVEL_ACTIONS=1 is allowed when billing is off or outside production (staging/dev).
func canUseHavelActionsEval(billingOn, flagOn, isProd, hasAccount bool, status, plan string) bool {
	if hasAccount && strings.EqualFold(strings.TrimSpace(status), "active") && strings.EqualFold(strings.TrimSpace(plan), "max") {
		return true
	}
	if flagOn && (!billingOn || !isProd) {
		return true
	}
	return false
}

// CanUseHavelActions reports whether ownerID is entitled to use Agentic Havel actions.
func CanUseHavelActions(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, ownerID int64) bool {
	billingOn := havelEnvTruthy(getenv, "UBYHOST_BILLING_ENABLED")
	flagOn := havelEnvTruthy(getenv, "UBYHOST_HAVEL_ACTIONS")
	isProd := havelIsProduction(getenv)
	if !billingOn || pool == nil || ownerID <= 0 {
		return canUseHavelActionsEval(billingOn, flagOn, isProd, false, "", "")
	}
	var status string
	var plan *string
	err := pool.QueryRow(ctx, `SELECT status, plan FROM billing_account WHERE owner_user_id = $1`, ownerID).Scan(&status, &plan)
	hasAccount := true
	if errors.Is(err, pgx.ErrNoRows) {
		hasAccount = false
	} else if err != nil {
		return false
	}
	planName := ""
	if plan != nil {
		planName = *plan
	}
	return canUseHavelActionsEval(billingOn, flagOn, isProd, hasAccount, status, planName)
}

func matchPropertyFromMessage(message string, props []HavelProperty) (HavelProperty, int, bool) {
	lower := strings.ToLower(message)
	for i, p := range props {
		name := strings.ToLower(strings.TrimSpace(p.Name))
		if name != "" && strings.Contains(lower, name) {
			return p, i, true
		}
	}
	if len(props) == 1 {
		return props[0], 0, true
	}
	return HavelProperty{}, 0, false
}

// ParseHavelActionIntent parses safe, structured intents from a host's message.
func ParseHavelActionIntent(message string, props []HavelProperty) (HavelActionIntent, bool) {
	text := strings.TrimSpace(message)
	if text == "" {
		return HavelActionIntent{}, false
	}
	lower := strings.ToLower(text)

	// 1. Write intent: create_stay (requires explicit create/add verb + 2 ISO dates).
	isCreateVerb := containsAny(lower,
		"vytvoř", "vytvor", "přidej", "pridej", "založ", "zaloz",
		"create stay", "add stay", "new stay", "book stay",
		"tạo lượt ở", "thêm lượt ở",
	)
	dates := havelActionISODateRE.FindAllString(text, 2)
	if isCreateVerb && len(dates) == 2 {
		prop, _, ok := matchPropertyFromMessage(text, props)
		var aptID int64
		if ok {
			aptID = prop.ID
		}
		guestCount := 1
		if m := havelActionGuestsRE.FindStringSubmatch(text); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				guestCount = n
			}
		}
		email := havelActionEmailRE.FindString(text)
		return HavelActionIntent{
			Kind:        "create_stay",
			ApartmentID: aptID,
			StayInput: actions.CreateStayInput{
				ApartmentID: aptID,
				DateFrom:    dates[0],
				DateTo:      dates[1],
				GuestCount:  guestCount,
				GuestEmail:  email,
			},
		}, true
	}

	// 2. Read-only: list_arrivals.
	if containsAny(lower,
		"příjezdy", "prijezdy", "kdo přijede", "kdo prijede", "nadcházející pobyty",
		"list arrivals", "upcoming arrivals", "who is arriving",
		"lượt đến", "khách sắp đến",
	) {
		days := 7
		if m := havelActionDaysRE.FindStringSubmatch(text); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				days = actions.ClampDaysAhead(n)
			}
		}
		return HavelActionIntent{Kind: "list_arrivals", DaysAhead: days}, true
	}

	// 3. Read-only: filing_status.
	if containsAny(lower,
		"stav hlášení", "stav hlaseni", "ubyport stav", "hlášení na policii",
		"filing status", "ubyport status", "police filings",
		"tình trạng khai báo", "trạng thái ubyport",
	) {
		return HavelActionIntent{Kind: "filing_status"}, true
	}

	// 4. Read-only: stay_fee_summary.
	if containsAny(lower,
		"poplatek z pobytu", "místní poplatek", "mistni poplatek", "souhrn poplatků",
		"stay fee", "stay fees", "tourist tax",
		"phí lưu trú",
	) {
		var year, month int
		if m := havelActionISOMonthRE.FindStringSubmatch(text); len(m) == 3 {
			year, _ = strconv.Atoi(m[1])
			month, _ = strconv.Atoi(m[2])
		}
		return HavelActionIntent{Kind: "stay_fee_summary", Year: year, Month: month}, true
	}

	// 5. Read-only: guest_link.
	if containsAny(lower,
		"odkaz pro hosty", "check-in odkaz", "guest link", "check-in link", "liên kết cho khách",
	) {
		prop, _, ok := matchPropertyFromMessage(text, props)
		var aptID int64
		if ok {
			aptID = prop.ID
		}
		return HavelActionIntent{Kind: "guest_link", ApartmentID: aptID}, true
	}

	return HavelActionIntent{}, false
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// BuildHavelStayConfirmCard builds the CSRF-protected confirm card for creating a stay.
func BuildHavelStayConfirmCard(preview actions.CreateStayData, propIndex int, lang, returnTo string) *HavelCard {
	hidden := [][2]string{
		{"apartment_id", strconv.FormatInt(preview.ApartmentID, 10)},
		{"date_from", preview.DateFrom},
		{"date_to", preview.DateTo},
		{"guest_count", strconv.Itoa(preview.GuestCount)},
		{"guest_email", preview.GuestEmail},
		{"note", preview.Note},
		{"return_to", HavelSafeLocalPath(returnTo, "/havel")},
	}
	return &HavelCard{
		Type:    havelConfirmCardType,
		Title:   "havel.action.title_create_stay",
		Confirm: "havel.action.confirm_stay",
		Action:  "/havel/action/confirm",
		Hidden:  hidden,
		Property: &HavelCardProperty{
			ID:    preview.ApartmentID,
			Name:  preview.ApartmentName,
			Index: propIndex,
		},
		DateFrom:   preview.DateFrom,
		DateTo:     preview.DateTo,
		Nights:     preview.Nights,
		Guests:     int64(preview.GuestCount),
		GuestEmail: preview.GuestEmail,
		Note:       preview.Note,
		Overlap:    preview.Overlap,
		Lang:       lang,
	}
}

// ProposeHavelAction inspects a host message for a safe Havel action intent.
// Standard hosts receive a calm Max upgrade note pointing to /predplatne.
// Entitled hosts run read-only actions immediately and preview write actions
// with dryRun=true before returning a Confirm Card.
func ProposeHavelAction(
	ctx context.Context,
	pool *pgxpool.Pool,
	getenv func(string) string,
	actor actions.Actor,
	props []HavelProperty,
	message, lang, returnTo string,
) (*HavelQuickActionProposal, bool, error) {
	intent, matched := ParseHavelActionIntent(message, props)
	if !matched {
		return nil, false, nil
	}
	if !CanUseHavelActions(ctx, pool, getenv, actor.OwnerUserID) {
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   havelCatalog.T(lang, "havel.action.max_required", nil),
			Links: []HavelLink{
				{Label: havelCatalog.T(lang, "havel.action.open_billing", nil), URL: "/predplatne"},
			},
			UpgradeRequired: true,
		}, true, nil
	}

	switch intent.Kind {
	case "create_stay":
		if intent.StayInput.ApartmentID <= 0 {
			return &HavelQuickActionProposal{
				Intent: intent.Kind,
				Text:   havelCatalog.T(lang, "havel.reason.property", nil),
			}, true, nil
		}
		res, err := actions.CreateStay(ctx, pool, actor, intent.StayInput, true)
		if err != nil {
			if ae, ok := actions.AsActionError(err); ok {
				return &HavelQuickActionProposal{Intent: intent.Kind, Text: ae.Message(lang)}, true, nil
			}
			return nil, true, err
		}
		propIdx := 0
		for i, p := range props {
			if p.ID == res.Data.ApartmentID {
				propIdx = i
				break
			}
		}
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   havelCatalog.T(lang, "havel.action.preview_stay", nil),
			Card:   BuildHavelStayConfirmCard(res.Data, propIdx, lang, returnTo),
		}, true, nil

	case "list_arrivals":
		res, err := actions.ListArrivals(ctx, pool, actor, intent.DaysAhead)
		if err != nil {
			return nil, true, err
		}
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   formatArrivalsAnswer(res.Data, lang),
			Links:  []HavelLink{{Label: havelCatalog.T(lang, "havel.page.stays", nil), URL: "/reservations"}},
		}, true, nil

	case "filing_status":
		res, err := actions.GetFilingStatus(ctx, pool, actor)
		if err != nil {
			return nil, true, err
		}
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   formatFilingStatusAnswer(res.Data, lang),
			Links:  []HavelLink{{Label: havelCatalog.T(lang, "havel.page.stays", nil), URL: "/reservations"}},
		}, true, nil

	case "stay_fee_summary":
		res, err := actions.GetStayFeeSummary(ctx, pool, actor, intent.Year, intent.Month)
		if err != nil {
			return nil, true, err
		}
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   formatStayFeeAnswer(res.Data, lang),
			Links:  []HavelLink{{Label: havelCatalog.T(lang, "havel.page.stay_fees", nil), URL: "/stay-fees"}},
		}, true, nil

	case "guest_link":
		if intent.ApartmentID <= 0 {
			return &HavelQuickActionProposal{
				Intent: intent.Kind,
				Text:   havelCatalog.T(lang, "havel.reason.property", nil),
			}, true, nil
		}
		res, err := actions.GetGuestLink(ctx, pool, getenv, actor, intent.ApartmentID)
		if err != nil {
			if ae, ok := actions.AsActionError(err); ok {
				return &HavelQuickActionProposal{Intent: intent.Kind, Text: ae.Message(lang)}, true, nil
			}
			return nil, true, err
		}
		propIdx := 0
		for i, p := range props {
			if p.ID == res.Data.ApartmentID {
				propIdx = i
				break
			}
		}
		card := &HavelCard{
			Type:  "show_guest_link",
			Title: "havel.card.title_link",
			Property: &HavelCardProperty{
				ID:    res.Data.ApartmentID,
				Name:  res.Data.ApartmentName,
				Index: propIdx,
			},
			Link:      res.Data.GuestURL,
			Pin:       res.Data.PIN,
			GuestsURL: fmt.Sprintf("/apartments/%d", res.Data.ApartmentID),
			Lang:      lang,
		}
		return &HavelQuickActionProposal{
			Intent: intent.Kind,
			Text:   res.Summary,
			Card:   card,
		}, true, nil
	}

	return nil, false, nil
}

func formatArrivalsAnswer(d actions.ListArrivalsData, lang string) string {
	if len(d.Arrivals) == 0 {
		switch lang {
		case "cs":
			return fmt.Sprintf("V příštích %d dnech (%s až %s) nemáte žádné nadcházející příjezdy.", d.DaysAhead, d.FromDate, d.ToDate)
		case "vi":
			return fmt.Sprintf("Không có lượt đến nào trong %d ngày tới (%s đến %s).", d.DaysAhead, d.FromDate, d.ToDate)
		default:
			return fmt.Sprintf("No upcoming arrivals in the next %d days (%s to %s).", d.DaysAhead, d.FromDate, d.ToDate)
		}
	}
	var b strings.Builder
	switch lang {
	case "cs":
		fmt.Fprintf(&b, "Nadcházející příjezdy na příštích %d dní (%d):", d.DaysAhead, len(d.Arrivals))
	case "vi":
		fmt.Fprintf(&b, "Các lượt đến trong %d ngày tới (%d):", d.DaysAhead, len(d.Arrivals))
	default:
		fmt.Fprintf(&b, "Upcoming arrivals for the next %d days (%d):", d.DaysAhead, len(d.Arrivals))
	}
	for i, a := range d.Arrivals {
		if i >= 10 {
			break
		}
		fmt.Fprintf(&b, "\n%d. %s: %s - %s (%d/%d, %s)", i+1, a.ApartmentName, a.DateFrom, a.DateTo, a.CompletedGuests, a.ExpectedGuests, a.FilingState)
	}
	return b.String()
}

func formatFilingStatusAnswer(d actions.FilingStatusData, lang string) string {
	switch lang {
	case "cs":
		return fmt.Sprintf("Přehled hlášení UbyPort (%d aktivních ubytování): čekající %d, připravené %d, přijaté %d, chybné %d, po termínu %d.",
			d.ActiveProperties, d.Pending, d.Ready, d.Accepted, d.Failed, d.Overdue)
	case "vi":
		return fmt.Sprintf("Tình trạng khai báo UbyPort (%d chỗ ở hoạt động): chờ xử lý %d, sẵn sàng %d, đã chấp nhận %d, lỗi %d, quá hạn %d.",
			d.ActiveProperties, d.Pending, d.Ready, d.Accepted, d.Failed, d.Overdue)
	default:
		return fmt.Sprintf("UbyPort filing summary (%d active properties): %d pending, %d ready, %d accepted, %d failed, %d overdue.",
			d.ActiveProperties, d.Pending, d.Ready, d.Accepted, d.Failed, d.Overdue)
	}
}

func formatStayFeeAnswer(d actions.StayFeeSummaryData, lang string) string {
	switch lang {
	case "cs":
		return fmt.Sprintf("Poplatek z pobytu za %s: %d nocí, %d hostů, celkem %d Kč.",
			d.PeriodKey, d.TotalNights, d.TotalGuests, d.TotalFeeCZK)
	case "vi":
		return fmt.Sprintf("Phí lưu trú kỳ %s: %d đêm, %d khách, tổng %d CZK.",
			d.PeriodKey, d.TotalNights, d.TotalGuests, d.TotalFeeCZK)
	default:
		return fmt.Sprintf("Stay fee summary for %s: %d nights, %d guests, %d CZK total.",
			d.PeriodKey, d.TotalNights, d.TotalGuests, d.TotalFeeCZK)
	}
}

// HavelConfirmActionHandler handles POST /havel/action/confirm.
// It verifies host login, CSRF, and Max/flag entitlement, then commits CreateStay
// with dryRun=false and writes an audit record.
func (d HavelDeps) HavelConfirmActionHandler(w http.ResponseWriter, r *http.Request) {
	c := d.enter(w, r)
	if c == nil {
		return
	}
	ctx := r.Context()
	ownerID := c.h.Workspace.ID
	if !CanUseHavelActions(ctx, d.Pool, d.Env.Getenv, ownerID) {
		wantsJSON := strings.Contains(r.Header.Get("Accept"), "application/json") || r.Header.Get("X-Havel") == "1"
		if wantsJSON {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   actions.ErrPlanRequired,
				"message": c.t("havel.action.max_required", nil),
			})
			return
		}
		http.Redirect(w, r, "/predplatne", http.StatusSeeOther)
		return
	}

	aptID, _ := strconv.ParseInt(strings.TrimSpace(c.form("apartment_id")), 10, 64)
	guestCount, _ := strconv.Atoi(strings.TrimSpace(c.form("guest_count")))
	in := actions.CreateStayInput{
		ApartmentID:    aptID,
		DateFrom:       strings.TrimSpace(c.form("date_from")),
		DateTo:         strings.TrimSpace(c.form("date_to")),
		GuestCount:     guestCount,
		GuestEmail:     strings.TrimSpace(c.form("guest_email")),
		Note:           strings.TrimSpace(c.form("note")),
		IdempotencyKey: strings.TrimSpace(c.form("idempotency_key")),
	}
	actor := actions.Actor{
		Type:          actions.ActorHavel,
		OwnerUserID:   ownerID,
		ActorUsername: c.h.Account.Username,
	}
	if gate := trustladder.CheckActionGate(ctx, d.Pool, trustladder.GateInput{
		OwnerID:         ownerID,
		ApartmentID:     in.ApartmentID,
		ActionType:      "create_stay",
		Tier:            1,
		ExplicitConfirm: c.form("confirm") != "0",
		Now:             c.at,
	}); !gate.Allowed {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": gate.Reason})
		return
	}
	res, err := actions.CreateStay(ctx, d.Pool, actor, in, false)
	if err != nil {
		if ae, ok := actions.AsActionError(err); ok {
			status := http.StatusBadRequest
			switch ae.Code {
			case actions.ErrNotFound:
				status = http.StatusNotFound
			case actions.ErrForbidden:
				status = http.StatusForbidden
			case actions.ErrConflict:
				status = http.StatusConflict
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   ae.Code,
				"field":   ae.Field,
				"message": ae.Message(c.lang),
			})
			return
		}
		havelServerError(w, err)
		return
	}

	wantsJSON := strings.Contains(r.Header.Get("Accept"), "application/json") || r.Header.Get("X-Havel") == "1"
	if wantsJSON {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":                       true,
			"reservation_id":           res.Data.ReservationID,
			"summary":                  res.Summary,
			"message":                  c.t("havel.action.created_stay", nil),
			"audit_written":            res.AuditWritten,
			"availability_sync_status": res.Data.AvailabilitySyncStatus,
			"availability_sync_error":  res.Data.AvailabilitySyncError,
			"url":                      fmt.Sprintf("/reservations/%d", res.Data.ReservationID),
		})
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/reservations/%d", res.Data.ReservationID), http.StatusSeeOther)
}
