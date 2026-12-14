package mail

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCancelledWithGuestsAllLanguages(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(goldenDir, "cancelled_cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	cases := parseCancelledCases(t, raw)
	if len(cases) == 0 {
		t.Fatal("no cancelled golden cases")
	}
	for _, lang := range []string{"cs", "en", "vi"} {
		for _, c := range cases {
			got, err := BuildCancelledWithGuests(goldenAppBase, goldenPublicBase, lang, c.PropertyName, c.DateFrom, c.Variant, c.ReservationID)
			if err != nil {
				t.Fatalf("%s (%s): %v", c.Name, lang, err)
			}
			if !strings.Contains(got.Subject, c.PropertyName) {
				t.Errorf("%s (%s): subject missing property: %q", c.Name, lang, got.Subject)
			}
			if !strings.Contains(got.HTML, `<html lang="`+lang+`">`) {
				t.Errorf("%s (%s): html lang mismatch", c.Name, lang)
			}
			if !strings.Contains(got.HTML, `padding:15px 28px;border-radius:10px;`) {
				t.Errorf("%s (%s): missing full-area clickable CTA", c.Name, lang)
			}
			if strings.Contains(got.Text, "%(") || strings.Contains(got.HTML, "%(") {
				t.Errorf("%s (%s): raw placeholder leaked", c.Name, lang)
			}
		}
	}
}

// TestCancelledWithGuestsRefusesUnknownVariant keeps the variant list closed.
func TestCancelledWithGuestsRefusesUnknownVariant(t *testing.T) {
	if _, err := BuildCancelledWithGuests(goldenAppBase, goldenPublicBase, "en", "Byt", "2026-05-06", "gone", 1); err != ErrCancelledVariant {
		t.Fatalf("want ErrCancelledVariant, got %v", err)
	}
}

type cancelledCase struct {
	Name          string `json:"name"`
	Variant       string `json:"variant"`
	PropertyName  string `json:"property_name"`
	DateFrom      string `json:"date_from"`
	ReservationID int64  `json:"reservation_id"`
}

func parseCancelledCases(t *testing.T, raw []byte) []cancelledCase {
	t.Helper()
	var cases []cancelledCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}
