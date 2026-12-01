package main

// Briefs B5 & M1: /welcome, /welcome/property, /welcome/ares, and
// /apartments/{id}/qr-card.pdf.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/onboarding"
)

func init() {
	registerRoutes(func(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
		onboarding.RegisterWelcome(mux, m.wrap, pool, os.Getenv, time.Now)
	})
}
