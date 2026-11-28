package guest

import (
	"bytes"
	"testing"
)

func TestQRGuideRenderHasNoEntryCodeSection(t *testing.T) {
	view := guidePageView{
		Page: Page{Lang: "en"},
		Door: "qr", Level: "everyone",
		Groups: []guideGroup{{Title: "Basics", Cards: []guideCardView{{Kind: "wifi", Title: "Wi-Fi", Steps: []string{"net"}}}}},
	}
	var buf bytes.Buffer
	if err := guideSet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, bad := range []string{"entry-code", "How to get in", "entry_code", "{{entry_code"} {
		if bytes.Contains([]byte(html), []byte(bad)) {
			t.Fatalf("qr guide contains %q", bad)
		}
	}
}
