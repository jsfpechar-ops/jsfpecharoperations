// Command ubyhost-mcp runs UbyHost's Model Context Protocol (MCP) server over
// stdio so MCP clients (Claude Desktop, Cursor, custom agents) can inspect and
// act on a single UbyHost host workspace with 4-tier permission safety.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mcp"
)

func main() {
	ownerFlag := flag.Int64("owner-id", 0, "UbyHost user_account.id to scope this MCP session to (or set UBYHOST_MCP_OWNER_ID)")
	flag.Parse()

	ownerID := *ownerFlag
	if ownerID <= 0 {
		if raw := os.Getenv("UBYHOST_MCP_OWNER_ID"); raw != "" {
			if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
				ownerID = v
			}
		}
	}
	if ownerID <= 0 {
		fmt.Fprintln(os.Stderr, "ubyhost-mcp: --owner-id or UBYHOST_MCP_OWNER_ID is required")
		os.Exit(2)
	}
	dsn := os.Getenv("UBYHOST_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "ubyhost-mcp: UBYHOST_DATABASE_URL is required")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ubyhost-mcp: db connect error: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	srv := &mcp.Server{
		Pool:       pool,
		PublicBase: hostweb.PublicBase(os.Getenv),
		Now:        time.Now,
	}
	if err := srv.ServeStdio(ctx, ownerID, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "ubyhost-mcp: stdio error: %v\n", err)
		os.Exit(1)
	}
}
