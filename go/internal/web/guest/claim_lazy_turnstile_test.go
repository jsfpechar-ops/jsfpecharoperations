package guest

import (
	"bytes"
	"strings"
	"testing"
)

func TestClaimSentLazyLoadsTurnstileScript(t *testing.T) {
	const eagerScript = `<script src="https://challenges.cloudflare.com/turnstile/v0/api.js" async defer></script>`

	var buf bytes.Buffer
	v := claimView{
		Page:             Page{Lang: "en"},
		StayFrom:         "2026-06-01",
		StayTo:           "2026-06-05",
		DeclaredGuests:   2,
		ClaimSent:        true,
		ClaimEmailMasked: "g***@example.test",
		RequireTurnstile: true,
		TurnstileSiteKey: "site-key-123",
	}
	if err := claimSet.ExecuteTemplate(&buf, "guest.base", v); err != nil {
		t.Fatalf("render claimSet: %v", err)
	}
	html := buf.String()
	if strings.Contains(html, eagerScript) {
		t.Error("claim_sent confirmation must not eagerly load Turnstile api.js")
	}
	if !strings.Contains(html, `data-lazy-turnstile`) {
		t.Error("claim_sent confirmation retry fold should carry data-lazy-turnstile")
	}
}

func TestStayGuideBlockUsesCompactCTANotOversizedButton(t *testing.T) {
	var buf bytes.Buffer
	v := stayView{
		Page: Page{Lang: "en"},
		Base: "/l/tok/1",
		GuideBlock: &stayGuideBlock{
			ExternalURL:  "https://github.com/example/guide",
			ExternalHost: "github.com",
		},
	}
	if err := staySet.ExecuteTemplate(&buf, "guest.base", v); err != nil {
		t.Fatalf("render staySet: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, `class="g-guide-cta"`) || !strings.Contains(html, `data-guide-external`) {
		t.Fatalf("expected compact .g-guide-cta external guide link, got:\n%s", html)
	}
	if strings.Contains(html, `class="g-btn" href="https://github.com/example/guide"`) {
		t.Error("external guide link must not render as oversized .g-btn")
	}
}
