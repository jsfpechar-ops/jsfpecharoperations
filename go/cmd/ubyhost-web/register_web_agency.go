package main

// Ultra Team Accounts & Property-Scoped RBAC (/team) + Owner Monthly Performance
// Statements (/statements). All routes enforce login, HasPMS capability, CSRF,
// and owner/tenant scoping inside their packages.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/statements"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/team"
)

func init() {
	registerRoutes(registerWebAgencyRoutes)
}

func registerWebAgencyRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	teamDeps := team.TeamDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
	}
	mux.Handle("GET /team", m.wrap("/team", teamDeps.TeamPageHandler))
	mux.Handle("POST /team/invite", m.wrap("/team/invite", teamDeps.TeamInviteHandler))
	mux.Handle("POST /team/members/{id}/role", m.wrap("/team/members/{id}/role", teamDeps.TeamRoleHandler))
	mux.Handle("POST /team/members/{id}/revoke", m.wrap("/team/members/{id}/revoke", teamDeps.TeamRevokeHandler))
	mux.Handle("POST /team/switch", m.wrap("/team/switch", teamDeps.TeamSwitchHandler))
	mux.Handle("GET /team/accept/{token}", m.wrap("/team/accept/{token}", teamDeps.TeamAcceptPageHandler))
	mux.Handle("POST /team/accept/{token}", m.wrap("/team/accept/{token}", teamDeps.TeamAcceptPostHandler))

	stmtDeps := statements.StatementsDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
	}
	mux.Handle("GET /statements", m.wrap("/statements", stmtDeps.StatementsPageHandler))
	mux.Handle("GET /statements/export.csv", m.wrap("/statements/export.csv", stmtDeps.StatementsCSVHandler))
}
