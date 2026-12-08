package main

// Public marketing, guide, calculator, and legal routes (go/internal/web/public).

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/public"
)

func init() {
	registerRoutes(func(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
		deps := public.Deps{Getenv: os.Getenv, SignedIn: func(r *http.Request) bool {
			// templating.render: a signed-in host without a language choice
			// gets English. Asked only at request time, never while building.
			c, err := r.Cookie(session.CookieName)
			if err != nil || c.Value == "" || pool == nil {
				return false
			}
			h, err := session.Load(r.Context(), pool, c.Value, time.Now(), os.Getenv)
			return err == nil && h != nil
		}}
		unsub := public.UnsubDeps{Pool: pool, Getenv: os.Getenv, SignedIn: deps.SignedIn}
		mux.Handle("GET /mail/unsubscribe/{token}", m.wrap("/mail/unsubscribe/{token}", public.UnsubscribeForm(unsub)))
		mux.Handle("POST /mail/unsubscribe/{token}", m.wrap("/mail/unsubscribe/{token}", public.UnsubscribeSubmit(unsub)))
		for _, path := range public.Paths {
			mux.Handle("GET "+path, m.wrap(path, public.Handler(path, deps)))
		}
		mux.Handle("GET /jak-to-funguje", m.wrap("/jak-to-funguje", public.ProductHandler(deps)))
		mux.Handle("GET /cenik", m.wrap("/cenik", public.PricingHandler(deps)))
		mux.Handle("GET /ultra", m.wrap("/ultra", public.UltraHandler(deps)))
		mux.Handle("GET /pruvodce", m.wrap("/pruvodce", public.GuidesHubHandler(deps)))
		mux.Handle(public.GuidePattern, m.wrap("/pruvodce/{slug}", public.GuideHandler(deps)))
		mux.Handle("GET /airbnb-ubyport", m.wrap("/airbnb-ubyport", public.CommercialHandler("airbnb-ubyport", deps)))
		mux.Handle("GET /booking-ubyport", m.wrap("/booking-ubyport", public.CommercialHandler("booking-ubyport", deps)))
		mux.Handle("GET /srovnani", m.wrap("/srovnani", public.CommercialHandler("srovnani", deps)))
		mux.Handle("GET /nastroje/kalkulacka-lhuty-ubyport", m.wrap("/nastroje/kalkulacka-lhuty-ubyport", public.DeadlineToolHandler(deps)))
		mux.Handle("GET /nastroje/kalkulacka-poplatku-z-pobytu", m.wrap("/nastroje/kalkulacka-poplatku-z-pobytu", public.StayFeeToolHandler(deps)))
	})
}
