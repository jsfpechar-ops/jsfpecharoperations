package main

// `ubyhost-web pms doctor` (read-only health check, exits 1 on any failed check)
// and the admin-only GET /admin/pms health page.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ops"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms/channex"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/pmsweb"
)

func init() {
	registerRoutes(registerPMSAdminRoutes)
	if len(os.Args) > 2 && os.Args[1] == "pms" && os.Args[2] == "doctor" {
		os.Exit(runPMSDoctor(os.Getenv, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 2 && os.Args[1] == "pms" && os.Args[2] == "recover" {
		os.Exit(runPMSRecover(os.Args[3:], os.Getenv, os.Stdout, os.Stderr))
	}
}

func registerPMSAdminRoutes(mux *http.ServeMux, m *metrics, pool *pgxpool.Pool) {
	deps := pmsweb.AdminHealthDeps{Pool: pool, Getenv: os.Getenv, Now: time.Now}
	const path = "/admin/pms"
	mux.Handle("GET "+path, m.wrap(path, pmsweb.AdminHealthHandler(deps)))

	baseURL := os.Getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	store := &pms.PGStore{Pool: pool}
	client := &channex.Client{BaseURL: baseURL, APIKey: os.Getenv("CHANNEX_API_KEY")}
	ing := &pms.BookingIngestor{
		Provider: client, Resolver: store, Writer: store, Exceptions: store,
		Unmapped: store, ProviderName: pmsProviderName, Now: time.Now,
	}
	actDeps := pmsweb.AdminActionDeps{
		Pool:   pool,
		Getenv: os.Getenv,
		Now:    time.Now,
		Replay: ing.ResolveUnmappedForProperty,
	}
	mux.Handle("POST "+path+"/replay-unmapped", m.wrap(path+"/replay-unmapped", pmsweb.AdminReplayUnmappedHandler(actDeps)))
	mux.Handle("POST "+path+"/resolve-send", m.wrap(path+"/resolve-send", pmsweb.AdminResolveSendHandler(actDeps)))
}

func runPMSDoctor(getenv func(string) string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	apiKey := getenv("CHANNEX_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(stderr, "pms doctor: CHANNEX_API_KEY is not set")
		return 1
	}
	pool, err := ops.Pool(ctx, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pms doctor: database unavailable")
		return 1
	}
	defer pool.Close()
	baseURL := getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	client := &channex.Client{BaseURL: baseURL, APIKey: apiKey}
	rep, err := pms.RunDoctor(ctx, &pms.PGStore{Pool: pool}, client, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "pms doctor: local store read failed")
		return 1
	}
	for _, c := range rep.Checks {
		status := "FAIL"
		if c.OK {
			status = "OK"
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\n", status, c.Name, c.Detail)
	}
	if !rep.OK {
		return 1
	}
	return 0
}

func runPMSRecover(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	since := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--since" && i+1 < len(args) {
			since = args[i+1]
		}
	}
	if _, err := time.Parse(time.RFC3339, since); err != nil {
		fmt.Fprintln(stderr, "pms recover: --since <RFC3339> is required")
		return 1
	}
	apiKey := getenv("CHANNEX_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(stderr, "pms recover: CHANNEX_API_KEY is not set")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := ops.Pool(ctx, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pms recover: database unavailable")
		return 1
	}
	defer pool.Close()
	baseURL := getenv("CHANNEX_BASE_URL")
	if baseURL == "" {
		baseURL = pmsDefaultBaseURL
	}
	store := &pms.PGStore{Pool: pool}
	client := &channex.Client{BaseURL: baseURL, APIKey: apiKey}
	ing := &pms.BookingIngestor{
		Provider: client, Resolver: store, Writer: store, Exceptions: store,
		Unmapped: store, ProviderName: pmsProviderName, Now: time.Now,
	}
	if err := ing.RecoverBookingsSince(ctx, since); err != nil {
		fmt.Fprintf(stderr, "pms recover: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "pms recover OK since=%s\n", since)
	return 0
}
