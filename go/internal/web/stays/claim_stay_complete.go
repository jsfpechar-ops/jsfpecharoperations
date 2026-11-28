package stays

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/calendar"
)

func claimStayFormsComplete(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string, st *claimStay, at time.Time) bool {
	var from, to string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(date_from::text,''), COALESCE(date_to::text,'') FROM reservation WHERE id = $1`, st.id).Scan(&from, &to); err != nil {
		return false
	}
	stays := []calendar.AlertStay{{ID: st.id, DateFrom: from, DateTo: to, Declared: st.declared, Override: st.override, Reduced: st.leadReduced}}
	progs, err := calendar.AlertProgresses(ctx, pool, getenv, stays, at)
	if err != nil {
		return false
	}
	p, ok := progs[st.id]
	if !ok || p.Unreadable {
		return false
	}
	if p.Status == "reported" || p.Status == "not_required" {
		return true
	}
	return p.Expected != nil && p.Filled >= *p.Expected && p.Incomplete == 0
}
