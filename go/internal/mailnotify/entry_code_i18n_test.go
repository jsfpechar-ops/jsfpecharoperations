package mailnotify

import (
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
)

func TestEntryCodeTypeLabelsResolveInAllGuestLanguages(t *testing.T) {
	t.Cleanup(func() { SetGuestLanguages(strings.Join(catalogue.GuestDefaultLanguages, ",")) })
	SetGuestLanguages("cs,de,en,es,fr,uk")

	langs := []string{"cs", "de", "en", "es", "fr", "uk"}
	for _, lang := range langs {
		for _, typ := range apartmententrycode.Types {
			key := "entry_code.type." + typ
			got := GuestText(lang, key, nil)
			if got == "" || got == key || strings.Contains(got, "entry_code.type.") {
				t.Errorf("GuestText(%q, %q) = %q, want translated label", lang, key, got)
			}
		}
	}

	if got := GuestText("en", "entry_code.type.building_entrance", nil); got != "Building entrance" {
		t.Errorf("en building_entrance = %q, want Building entrance", got)
	}
	if got := GuestText("cs", "entry_code.type.building_entrance", nil); got != "Vchod do domu" {
		t.Errorf("cs building_entrance = %q, want Vchod do domu", got)
	}
}
