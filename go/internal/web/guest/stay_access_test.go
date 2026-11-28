package guest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
)

func TestAccessBlockTemplateOrder(t *testing.T) {
	view := stayView{
		Page: Page{Lang: "en"},
		AccessBlock: &stayAccessBlock{
			ShowTitle: true,
			Lines: []stayAccessLine{
				{Label: "Gate", Code: "1111"},
				{Label: "Building entrance", Code: "2222"},
				{Label: "Your door code", Door: &doorCodeCard{State: "issued", PIN: "4815", Checkin: "14:00", Checkout: "10:00"}},
				{Label: "Garage", Code: "3333"},
			},
		},
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
		StayFrom: "2026-06-01", StayTo: "2026-06-05",
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if !strings.Contains(html, "How to get in") {
		t.Fatal("missing section title")
	}
	gate := strings.Index(html, "Gate")
	building := strings.Index(html, "Building entrance")
	door := strings.Index(html, "4815")
	garage := strings.Index(html, "Garage")
	if gate < 0 || building < 0 || door < 0 || garage < 0 || !(gate < building && building < door && door < garage) {
		t.Fatalf("order wrong: gate=%d building=%d door=%d garage=%d", gate, building, door, garage)
	}
	if !strings.Contains(html, `id="door-code"`) {
		t.Fatal("door-code id")
	}
}

func TestGuideBlockExternalOnly(t *testing.T) {
	view := stayView{
		Page:        Page{Lang: "en"},
		Base:        "/l/tok/1",
		GuideBlock:  &stayGuideBlock{ExternalURL: "https://www.notion.so/page", ExternalHost: "www.notion.so"},
		StayFrom:    "2026-06-01",
		StayTo:      "2026-06-05",
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if !strings.Contains(html, "www.notion.so") || !strings.Contains(html, `rel="noopener noreferrer"`) {
		t.Fatal("external guide host/link", html)
	}
	if strings.Contains(html, "/guide") {
		t.Fatal("unexpected internal guide")
	}
}

func TestBuildStayAccessDegradesOnEntryLoadError(t *testing.T) {
	// Template: door still shows via AccessBlock when no entry rows but Door set on line.
	door := &doorCodeCard{State: "issued", PIN: "4815", Checkin: "14:00", Checkout: "10:00"}
	block := &stayAccessBlock{
		ShowTitle: true,
		Lines:     []stayAccessLine{{Label: "Your door code", Door: door}},
	}
	view := stayView{
		Page:        Page{Lang: "en"},
		AccessBlock: block,
		DoorCode:    door,
		StayFrom:    "2026-06-01", StayTo: "2026-06-05",
		HasExpected: true, Expected: 1, Filled: 1, HasRemaining: true, Remaining: 0, Confirmed: true,
	}
	var buf bytes.Buffer
	if err := staySet.ExecuteTemplate(&buf, "guest.base", view); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "4815") {
		t.Fatal("door pin missing on degrade path")
	}
}

func TestExternalGuideHostRejectsBadURL(t *testing.T) {
	cases := []string{
		"http://evil.test/",
		"https://user:pass@host.test/",
		"https://host.test:8443/",
		"https://127.0.0.1/",
	}
	for _, raw := range cases {
		if u, h := apartmententrycode.ExternalGuideHost(raw); u != "" || h != "" {
			t.Fatalf("%q: got %q %q", raw, u, h)
		}
	}
}
