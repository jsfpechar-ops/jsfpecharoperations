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

func TestValidateSaveEntryCodeInstructions(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ok300 := strings.Repeat("a", 300)
	form := &SaveForm{CodeType: "gate", Instructions: "  Ring the bell  "}
	ValidateSave(form, "1234", at, time.UTC)
	if len(form.Errors) != 0 {
		t.Fatalf("trimmed instructions should validate, errors=%v", form.Errors)
	}
	if form.Instructions != "Ring the bell" {
		t.Fatalf("instructions trimmed: got %q", form.Instructions)
	}
	form = &SaveForm{CodeType: "gate", Instructions: ok300}
	ValidateSave(form, "1234", at, time.UTC)
	if len(form.Errors) != 0 {
		t.Fatalf("300 runes should be allowed, errors=%v", form.Errors)
	}
	form = &SaveForm{CodeType: "gate", Instructions: ok300 + "x"}
	ValidateSave(form, "1234", at, time.UTC)
	if form.Errors["instructions"] != "flash.error.access_page.instructions" {
		t.Fatalf("expected instructions error, got errors=%v", form.Errors)
	}
}
