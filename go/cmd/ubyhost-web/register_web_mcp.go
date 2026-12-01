package main

// UbyHost Streamable HTTP Model Context Protocol (MCP) endpoint (/mcp).
// Dormant (404) until UBYHOST_MCP_ENABLED=1 and UBYHOST_MCP_TOKENS are set.

import (
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mcp"
)

func init() { registerRoutes(registerWebMCP) }

func registerWebMCP(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	h := mcp.HTTPHandler{
		Server: &mcp.Server{
			Pool:       pool,
			PublicBase: hostweb.PublicBase(os.Getenv),
			Now:        time.Now,
		},
		Getenv: os.Getenv,
	}
	mux.Handle("POST /mcp", m.wrap("POST /mcp", h.ServeHTTP))
	mux.Handle("GET /mcp", m.wrap("GET /mcp", h.ServeHTTP))
}
