package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ops"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == "reencrypt-data-key" {
		os.Exit(runReencryptDataKey(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	}
}

func runReencryptDataKey(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cfg := ops.ReencryptConfig{}
	for _, a := range args {
		switch a {
		case "--dry-run":
			cfg.DryRun = true
		case "--check":
			cfg.Check = true
		case "--apply":
			cfg.Apply = true
		case "--backup-verified":
			cfg.BackupVerified = true
		default:
			fmt.Fprintln(stderr, "usage: ubyhost-web reencrypt-data-key [--dry-run|--check|--apply --backup-verified]")
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := ops.Pool(ctx, getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer pool.Close()
	mf, err := ops.Keys(getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	code, runErr := ops.RunReencryptDataKey(ctx, pool, mf, cfg, getenv, stdout)
	if runErr != nil {
		fmt.Fprintln(stderr, runErr)
		if code != 0 {
			return code
		}
		return 1
	}
	return code
}
