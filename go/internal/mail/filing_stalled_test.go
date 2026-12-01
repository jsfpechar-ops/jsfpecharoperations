package mail

import (
	"strings"
	"testing"
)

func TestBuildFilingStalledCauses(t *testing.T) {
	url := "https://app.example.test/apartments/7?view=bookings"
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, cause := range []string{"setup", "auth", "manual", "failed", ""} {
			c, err := BuildFilingStalled("https://example.test", lang, "Byt 7", 36, cause, url, "")
			if err != nil {
				t.Fatalf("lang %q cause %q: %v", lang, cause, err)
			}
			if !strings.Contains(c.Subject, "Byt 7") {
				t.Fatalf("lang %q cause %q: subject %q", lang, cause, c.Subject)
			}
			reason := stalledByLang[lang].causes[cause]
			if !strings.Contains(c.Text, reason) {
				t.Fatalf("lang %q cause %q: text lacks reason", lang, cause)
			}
			if !strings.Contains(c.Text, "36") {
				t.Fatalf("lang %q cause %q: text lacks count", lang, cause)
			}
			if !strings.Contains(c.HTML, `<html lang="`+lang+`">`) {
				t.Fatalf("lang %q cause %q: html lang mismatch", lang, cause)
			}
			if strings.Contains(c.Text, "%(") || strings.Contains(c.HTML, "%(") {
				t.Fatalf("lang %q cause %q: unfilled placeholder", lang, cause)
			}
		}
	}
}

func TestBuildFilingStalledOperatorCopy(t *testing.T) {
	c, err := BuildFilingStalled("https://example.test", "cs", "Byt 7", 36, "setup",
		"https://app.example.test/apartments/7?view=settings&section=reporting#ubyport", "jan")
	if err != nil {
		t.Fatal(err)
	}
	if c.Subject != "[Operator] Guests not reported: Byt 7 (jan)" {
		t.Fatalf("subject %q", c.Subject)
	}
	if !strings.Contains(c.Text, "Workspace: jan") {
		t.Fatalf("text lacks workspace fact")
	}
	if !strings.Contains(c.HTML, `<html lang="en">`) {
		t.Fatalf("operator copy must stay English")
	}
}

func TestBuildFilingStalledUnknownCause(t *testing.T) {
	c, err := BuildFilingStalled("https://example.test", "en", "Byt 7", 3, "bogus", "https://x.test/", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Text, stalledByLang["en"].causes[""]) {
		t.Fatal("unknown cause does not read as the unknown cause")
	}
}
