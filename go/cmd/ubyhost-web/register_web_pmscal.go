package main

// Ultra calendar and canonical ARI editor (brief 2138). Mounted only for accounts
// whose billing capabilities include HasARI; every other account gets a 404.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmscal"
)

func init() {
	registerRoutes(registerPMSCalRoutes)
}

func registerPMSCalRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	var prov pms.Provider
	if key := os.Getenv("CHANNEX_API_KEY"); key != "" {
		baseURL := os.Getenv("CHANNEX_BASE_URL")
		if baseURL == "" {
			baseURL = pmsDefaultBaseURL
		}
		prov = &channex.Client{BaseURL: baseURL, APIKey: key}
	}
	deps := pmscal.CalendarDeps{Pool: pool, Getenv: os.Getenv, Now: time.Now, Provider: prov}
	mux.Handle("GET /calendar", m.wrap("/calendar", pmscal.CalendarPageHandler(deps)))
	mux.Handle("POST /calendar/ari", m.wrap("/calendar/ari", pmscal.ARISaveHandler(deps)))
	mux.Handle("POST /calendar/assign-unit", m.wrap("/calendar/assign-unit", pmscal.AssignUnitHandler(deps)))
	mux.Handle("GET /calendar/pricing", m.wrap("/calendar/pricing", pmscal.PricingPageHandler(deps)))
	mux.Handle("POST /calendar/pricing/category", m.wrap("/calendar/pricing/category", pmscal.PricingCategoryPostHandler(deps)))
	mux.Handle("POST /calendar/pricing/unit-category", m.wrap("/calendar/pricing/unit-category", pmscal.PricingUnitCategoryPostHandler(deps)))
	mux.Handle("POST /calendar/pricing/rate-plan", m.wrap("/calendar/pricing/rate-plan", pmscal.PricingRatePlanPostHandler(deps)))
	mux.Handle("POST /calendar/pricing/rule", m.wrap("/calendar/pricing/rule", pmscal.PricingRulePostHandler(deps)))
	mux.Handle("POST /calendar/pricing/rule/{id}/delete", m.wrap("/calendar/pricing/rule/{id}/delete", pmscal.PricingRuleDeleteHandler(deps)))
}
