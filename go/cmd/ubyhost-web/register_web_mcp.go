package main

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mcp"
)

func init() { registerRoutes(registerWebMCP) }

// registerWebMCP mounts the flag-gated UbyHost MCP server and its host settings
// page. It must not use the pool at registration time.
func registerWebMCP(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	mux.Handle("POST /mcp", m.wrap("/mcp", mcp.Handler(mcp.ServerDeps{
		Pool:   pool,
		Getenv: os.Getenv,
	})))
	settingsDeps := mcp.SettingsDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
	}
	mux.Handle("GET /settings/mcp", m.wrap("/settings/mcp", mcp.SettingsPageHandler(settingsDeps)))
	mux.Handle("POST /settings/mcp/token", m.wrap("/settings/mcp/token", mcp.SettingsTokenHandler(settingsDeps)))
}
