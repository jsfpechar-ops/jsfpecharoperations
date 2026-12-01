package properties

import (
	"strings"
	"testing"
)

func TestLetterJSONMessageTranslatesFilledAndMissingLabels(t *testing.T) {
	for _, lang := range []string{"en", "cs"} {
		msg := letterJSONMessage(lang, "ok", []string{"uby_idub", "uby_ws_user"}, []string{"uby_ws_password"})
		if msg == "" {
			t.Fatalf("%s: empty message", lang)
		}
		for _, leaked := range []string{"police_letter.", "setup.label."} {
			if strings.Contains(msg, leaked) {
				t.Errorf("%s: raw i18n key leaked in letterJSONMessage: %q", lang, msg)
			}
		}
	}
	en := letterJSONMessage("en", "ok", []string{"uby_idub"}, []string{"uby_ws_password"})
	if !strings.Contains(en, "Filled from your letter:") || !strings.Contains(en, "Accommodation number (IDUB)") {
		t.Errorf("unexpected en message: %q", en)
	}
}
