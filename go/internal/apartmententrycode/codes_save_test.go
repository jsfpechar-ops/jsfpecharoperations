package apartmententrycode

import (
	"strings"
	"testing"
	"time"
)

func TestValidateSaveTrimsCustomLabel(t *testing.T) {
	pad := strings.Repeat("x", 58) + "  "
	form := &SaveForm{CodeType: "other", CustomLabel: pad}
	ValidateSave(form, "1234", time.Now(), time.UTC)
	if len(form.Errors) != 0 {
		t.Fatalf("expected valid trimmed label, errors=%v", form.Errors)
	}
	if form.CustomLabel != strings.TrimSpace(pad) {
		t.Fatalf("want trimmed label on form, got %q", form.CustomLabel)
	}
}

func TestDisplayDateShortISO(t *testing.T) {
	if got := DisplayDate("2026-11", time.UTC); got != "" {
		t.Fatalf("short iso must not panic and must return empty, got %q", got)
	}
}
