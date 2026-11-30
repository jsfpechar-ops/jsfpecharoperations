package main

import (
	"os"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/guest"
)

func init() {
	configureGuestLanguages(os.Getenv)
}

// configureGuestLanguages applies UBYHOST_GUEST_LANGS once across all Go
// guest-facing packages (web pages, mailnotify builders, and invoice mail).
func configureGuestLanguages(getenv func(string) string) {
	if getenv == nil {
		return
	}
	raw := strings.TrimSpace(getenv("UBYHOST_GUEST_LANGS"))
	if raw == "" {
		return
	}
	mailnotify.SetGuestLanguages(raw)
	mail.SetGuestLanguages(raw)
	guest.SetGuestLanguages(raw)
}
