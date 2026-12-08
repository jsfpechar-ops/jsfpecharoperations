package main

// Guest reviews feed (brief 2139). Every route checks the HasReviews capability inside
// internal/web/reviews and answers 404 for other plans.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/aigateway"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/reviews"
)

func init() {
	registerRoutes(registerWebReviewsRoutes)
}

func registerWebReviewsRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	baseURL := os.Getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	client := &channex.Client{BaseURL: baseURL, APIKey: os.Getenv("CHANNEX_API_KEY")}
	gw := aigateway.New(pool, aigateway.ConfigFromEnv(os.LookupEnv))
	deps := reviews.Deps{
		Pool:     pool,
		Getenv:   os.Getenv,
		Now:      time.Now,
		Provider: client,
		Drafter:  reviews.GatewayDrafter{GW: gw},
	}
	const base = "/reviews"
	mux.Handle("GET "+base, m.wrap(base, reviews.PageHandler(deps)))
	mux.Handle("POST "+base+"/{id}/draft", m.wrap(base+"/{id}/draft", reviews.DraftHandler(deps)))
	mux.Handle("POST "+base+"/{id}/reply", m.wrap(base+"/{id}/reply", reviews.ReplyHandler(deps)))
}
