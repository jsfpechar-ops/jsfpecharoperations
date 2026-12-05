package main

// Booking-confirmation email intake: POST /intake/booking-email (dormant 404
// until UBYHOST_INTAKE_SECRET is set).

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/intake"
)

func init() {
	registerRoutes(registerIntake)
}

func registerIntake(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	h := intake.BookingEmailHandler(intake.HandlerDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
	})
	mux.Handle("POST /intake/booking-email", m.wrap("/intake/booking-email", h))
}
