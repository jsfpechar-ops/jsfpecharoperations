package pmscal

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type pricingPageData struct {
	Apartments []Apartment
	Categories []pms.SpaceCategory
	Plans      []pms.DerivedRatePlan
	Rules      []pms.PricingRule
	Notice     string
}

func (d CalendarDeps) pricingCSRF(w http.ResponseWriter, r *http.Request, at time.Time) bool {
	if d.CSRF != nil {
		return d.CSRF(w, r, at)
	}
	ok, _ := hostweb.PostCSRF(w, r, d.getenv, at)
	if !ok {
		http.Error(w, "Forbidden", http.StatusForbidden)
	}
	return ok
}

func pricingFail(w http.ResponseWriter, what string, err error) {
	log.Printf("pricing %s: %v", what, err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}

func (d CalendarDeps) renderPricing(w http.ResponseWriter, r *http.Request, h *session.Host, data pricingPageData, at time.Time) {
	page := layout.Page{
		Title:    calendarCatalog.T(hostweb.Lang(r), "pmscal.pricing.title", nil),
		Nav:      "apartments",
		BodyKind: "detail",
		V2:       true,
		Status:   http.StatusOK,
	}
	if err := layout.Render(w, r, layout.Env{Pool: d.Pool, Getenv: d.getenv, Now: at}, h, page, calendarTemplates, "pricing", data); err != nil {
		log.Printf("pricing render: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// PricingPageHandler handles GET /calendar/pricing.
func PricingPageHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		owner := sc.host.Workspace.ID
		ps := &pms.PGStore{Pool: deps.Pool}
		data := pricingPageData{Apartments: sc.apts}
		var err error
		if data.Categories, err = ps.ListSpaceCategories(r.Context(), owner); err != nil {
			pricingFail(w, "categories", err)
			return
		}
		if data.Rules, err = ps.ListPricingRules(r.Context(), owner); err != nil {
			pricingFail(w, "rules", err)
			return
		}
		for _, a := range sc.apts {
			plans, err := ps.ListRatePlans(r.Context(), owner, a.ID)
			if err != nil {
				pricingFail(w, "rate plans", err)
				return
			}
			data.Plans = append(data.Plans, plans...)
		}
		switch notice := r.URL.Query().Get("notice"); {
		case notice == "deleted":
			data.Notice = "pmscal.notice.deleted"
		case notice == "saved", r.URL.Query().Get("saved") == "1":
			data.Notice = "pmscal.notice.saved"
		}
		deps.renderPricing(w, r, sc.host, data, at)
	}
}

func parsePricingDate(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	_, err := time.Parse(time.DateOnly, raw)
	return raw, err == nil
}

func normalizeWeekdays(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 || n > 6 {
			return "", false
		}
		out = append(out, strconv.Itoa(n))
	}
	return strings.Join(out, ","), true
}

// PricingRatePlanPostHandler handles POST /calendar/pricing/rate-plan. The child plan
// stays on its parent's apartment; a parent outside the owner's apartments is a 404.
func PricingRatePlanPostHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if !deps.pricingCSRF(w, r, at) {
			return
		}
		parentID, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("parent_rate_plan_id")), 10, 64)
		kind := strings.TrimSpace(r.PostForm.Get("plan_kind"))
		title := strings.TrimSpace(r.PostForm.Get("title"))
		offset, offErr := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("offset_percent")))
		if err != nil || offErr != nil || title == "" || len(title) > 120 || offset < -90 || offset > 200 ||
			(kind != pms.RatePlanKindNonRefundable && kind != pms.RatePlanKindDerived) {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		owner := sc.host.Workspace.ID
		ps := &pms.PGStore{Pool: deps.Pool}
		var parent *pms.DerivedRatePlan
		for _, a := range sc.apts {
			plans, err := ps.ListRatePlans(r.Context(), owner, a.ID)
			if err != nil {
				pricingFail(w, "rate plans", err)
				return
			}
			for i := range plans {
				if plans[i].ID == parentID {
					parent = &plans[i]
				}
			}
			if parent != nil {
				break
			}
		}
		if parent == nil {
			http.NotFound(w, r)
			return
		}
		currency := parent.Currency
		if currency == "" {
			currency = "CZK"
		}
		now := at.UTC().Format(time.RFC3339)
		rec := pms.DerivedRatePlan{
			OwnerUserID:      owner,
			ApartmentID:      parent.ApartmentID,
			ParentRatePlanID: parent.ID,
			Kind:             kind,
			Title:            title,
			Currency:         currency,
			OffsetBps:        offset * 100,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if _, err := ps.CreateDerivedRatePlan(r.Context(), rec); err != nil {
			if errors.Is(err, pms.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			pricingFail(w, "create rate plan", err)
			return
		}
		http.Redirect(w, r, "/calendar/pricing?notice=saved", http.StatusSeeOther)
	}
}

// PricingRulePostHandler handles POST /calendar/pricing/rule. An empty or zero
// apartment_id applies the rule to every apartment the owner has.
func PricingRulePostHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if !deps.pricingCSRF(w, r, at) {
			return
		}
		var aptID *int64
		if raw := strings.TrimSpace(r.PostForm.Get("apartment_id")); raw != "" && raw != "0" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			apt, owned := ownedApartment(sc.apts, id)
			if !owned {
				http.NotFound(w, r)
				return
			}
			aptID = &apt.ID
		}
		title := strings.TrimSpace(r.PostForm.Get("title"))
		ruleKind := strings.TrimSpace(r.PostForm.Get("rule_kind"))
		channel := strings.TrimSpace(r.PostForm.Get("channel_code"))
		dateFrom, okFrom := parsePricingDate(strings.TrimSpace(r.PostForm.Get("date_from")))
		dateTo, okTo := parsePricingDate(strings.TrimSpace(r.PostForm.Get("date_to")))
		days, okDays := normalizeWeekdays(strings.TrimSpace(r.PostForm.Get("days_of_week")))
		pct, pctErr := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("adjustment_percent")))
		if title == "" || len(title) > 120 || !okFrom || !okTo || !okDays || pctErr != nil || pct < -90 || pct > 300 ||
			(dateFrom != "" && dateTo != "" && dateFrom > dateTo) || !validRuleKind(ruleKind) || !validRuleChannel(channel) {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		now := at.UTC().Format(time.RFC3339)
		rec := pms.PricingRule{
			OwnerUserID:   sc.host.Workspace.ID,
			ApartmentID:   aptID,
			Title:         title,
			RuleKind:      ruleKind,
			ChannelCode:   channel,
			DateFrom:      dateFrom,
			DateTo:        dateTo,
			DaysOfWeek:    days,
			AdjustmentBps: pct * 100,
			Priority:      100,
			Enabled:       true,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if _, err := (&pms.PGStore{Pool: deps.Pool}).UpsertPricingRule(r.Context(), rec); err != nil {
			if errors.Is(err, pms.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			pricingFail(w, "create rule", err)
			return
		}
		http.Redirect(w, r, "/calendar/pricing?notice=saved", http.StatusSeeOther)
	}
}

// PricingRuleDeleteHandler handles POST /calendar/pricing/rule/{id}/delete.
func PricingRuleDeleteHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if !deps.pricingCSRF(w, r, at) {
			return
		}
		ruleID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		err = (&pms.PGStore{Pool: deps.Pool}).DeletePricingRule(r.Context(), sc.host.Workspace.ID, ruleID)
		switch {
		case err == nil:
		case errors.Is(err, pms.ErrNotFound):
			http.NotFound(w, r)
			return
		default:
			pricingFail(w, "delete rule", err)
			return
		}
		http.Redirect(w, r, "/calendar/pricing?notice=deleted", http.StatusSeeOther)
	}
}

func validRuleKind(kind string) bool {
	switch kind {
	case "weekend", "seasonal", "channel_markup":
		return true
	}
	return false
}

func validRuleChannel(code string) bool {
	switch code {
	case "ALL", "BDC", "ABB", "VRB", "DIRECT":
		return true
	}
	return false
}

// PricingCategoryPostHandler handles POST /calendar/pricing/category.
func PricingCategoryPostHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if !deps.pricingCSRF(w, r, at) {
			return
		}
		title := strings.TrimSpace(r.PostForm.Get("title"))
		if title == "" || len(title) > 120 {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		rec := pms.SpaceCategory{OwnerUserID: sc.host.Workspace.ID, Title: title}
		if _, err := (&pms.PGStore{Pool: deps.Pool}).CreateSpaceCategory(r.Context(), rec); err != nil {
			pricingFail(w, "create category", err)
			return
		}
		http.Redirect(w, r, "/calendar/pricing?saved=1", http.StatusSeeOther)
	}
}

// PricingUnitCategoryPostHandler handles POST /calendar/pricing/unit-category.
// An empty category_id clears the apartment's category.
func PricingUnitCategoryPostHandler(deps CalendarDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.now()
		sc, ok := deps.scope(w, r, at)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if !deps.pricingCSRF(w, r, at) {
			return
		}
		owner := sc.host.Workspace.ID
		aptID, err := strconv.ParseInt(strings.TrimSpace(r.PostForm.Get("apartment_id")), 10, 64)
		apt, owned := ownedApartment(sc.apts, aptID)
		if err != nil || !owned {
			http.NotFound(w, r)
			return
		}
		ps := &pms.PGStore{Pool: deps.Pool}
		var categoryID *int64
		if raw := strings.TrimSpace(r.PostForm.Get("category_id")); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			cats, err := ps.ListSpaceCategories(r.Context(), owner)
			if err != nil {
				pricingFail(w, "categories", err)
				return
			}
			found := false
			for _, c := range cats {
				if c.ID == id {
					found = true
					break
				}
			}
			if !found {
				http.NotFound(w, r)
				return
			}
			categoryID = &id
		}
		err = ps.SetApartmentSpaceCategory(r.Context(), owner, apt.ID, categoryID)
		switch {
		case err == nil:
		case errors.Is(err, pms.ErrNotFound):
			http.NotFound(w, r)
			return
		default:
			pricingFail(w, "assign category", err)
			return
		}
		http.Redirect(w, r, "/calendar/pricing?saved=1", http.StatusSeeOther)
	}
}
