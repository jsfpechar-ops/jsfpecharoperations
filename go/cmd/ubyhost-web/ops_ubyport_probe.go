package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == "ubyport-probe" {
		os.Exit(runUbyPortProbe(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	}
}

func runUbyPortProbe(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ubyport-probe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "build and validate SOAP envelopes without network I/O")
	asJSON := fs.Bool("json", true, "emit structured JSON proof report (default true)")
	testDup := fs.Bool("test-duplicate", true, "resend synthetic record to verify code 150 (T1)")
	testInvalid := fs.Bool("test-invalid", true, "send invalid synthetic record to verify rejection parsing")
	endpointOverride := fs.String("endpoint", "", "override UBYPORT_PROBE_ENDPOINT")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg := ubyport.ProbeConfigFromEnv(getenv)
	if *endpointOverride != "" {
		cfg.Endpoint = *endpointOverride
	}
	cfg.DryRun = *dryRun
	cfg.RunDuplicate = *testDup
	cfg.RunInvalid = *testInvalid

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	report, err := ubyport.RunProbe(ctx, cfg, nil)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Fprintf(stdout, "UbyPort A3 Probe (%s) all_passed=%v\n", report.CheckedAtUTC, report.AllPassed)
		for _, c := range report.Cases {
			fmt.Fprintf(stdout, "  - %-14s ok=%-5v class=%s stamp=%s pdf_bytes=%d t1=%s\n",
				c.Case, c.OK, c.Classification, c.PseudoStamp, c.ReceiptPDFBytes, c.T1Outcome)
		}
	}
	if !report.AllPassed {
		return 1
	}
	return 0
}
