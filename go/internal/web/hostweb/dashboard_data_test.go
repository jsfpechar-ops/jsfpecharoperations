package hostweb

import (
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/stays"
)

// PR #1385: awaiting_verification must not hijack dashboard calendar into a
// warning tone when ID verification is optional — same barTone as ready.
func TestBarToneTreatsAwaitingVerificationLikeReady(t *testing.T) {
	base := stays.Row{
		Reservation: stays.Reservation{InternalName: "Flat A", Source: "airbnb"},
	}
	ready := base
	ready.Progress.Status = "ready"
	awaiting := base
	awaiting.Progress.Status = "awaiting_verification"

	if got := barTone(ready); got != "ready" {
		t.Fatalf("ready status tone = %q, want ready", got)
	}
	if got := barTone(awaiting); got != "ready" {
		t.Fatalf("awaiting_verification tone = %q, want ready (not action/verify)", got)
	}

	demo := awaiting
	demo.Reservation.Source = "demo"
	if got := barTone(demo); got != "neutral" {
		t.Fatalf("demo awaiting_verification tone = %q, want neutral", got)
	}
}
