package main

// Public AI discovery endpoints: /llms.txt and /.well-known/ubyhost-mcp.json.

import (
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mcp"
)

func init() {
	registerRoutes(registerWebAIDiscovery)
}

func registerWebAIDiscovery(mux *http.ServeMux, m *metrics, _ *pgxpool.Pool) {
	base := os.Getenv("UBYHOST_PUBLIC_BASE_URL")
	mux.Handle("GET /llms.txt", m.wrap("/llms.txt", mcp.LLMsTxtHandler(base)))
	mux.Handle("GET /.well-known/ubyhost-mcp.json", m.wrap("/.well-known/ubyhost-mcp.json", mcp.WellKnownMCPHandler(base)))
}
