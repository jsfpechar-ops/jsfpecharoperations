package mailnotify

import (
	"strings"
	"testing"
)

func TestGuestGuideBlocksPrimaryUbyHost(t *testing.T) {
	g := &GuestGuide{GuideURL: "https://example.com/l/t/1/guide"}
	sec := GuestGuideBlocks("en", g, GuideBlockPrimary, false)
	html := strings.Join(sec.Blocks, "")
	if !strings.Contains(html, BrandAction) {
		t.Fatal("expected primary terracotta button")
	}
	if !strings.Contains(html, `href="https://example.com/l/t/1/guide"`) {
		t.Fatal("missing guide href")
	}
	if !strings.Contains(html, "Your guide") {
		t.Fatal("missing title")
	}
}

func TestGuestGuideBlocksExternalOnly(t *testing.T) {
	g := &GuestGuide{ExternalURL: "https://www.notion.so/x", ExternalHost: "www.notion.so"}
	sec := GuestGuideBlocks("en", g, GuideBlockPrimary, false)
	html := strings.Join(sec.Blocks, "")
	if !strings.Contains(html, `href="https://www.notion.so/x"`) {
		t.Fatal("external button href")
	}
	if !strings.Contains(html, "www.notion.so") {
		t.Fatal("domain in button label")
	}
}

func TestGuestGuideBlocksBothGuides(t *testing.T) {
	g := &GuestGuide{
		GuideURL:     "https://example.com/l/t/1/guide",
		ExternalURL:  "https://www.notion.so/x",
		ExternalHost: "www.notion.so",
	}
	sec := GuestGuideBlocks("en", g, GuideBlockPrimary, false)
	html := strings.Join(sec.Blocks, "")
	if strings.Count(html, BrandAction) < 1 {
		t.Fatal("primary button")
	}
	if !strings.Contains(html, `href="https://www.notion.so/x"`) {
		t.Fatal("secondary external quiet link")
	}
}

func TestGuestGuideBlocksSecondaryCallout(t *testing.T) {
	g := &GuestGuide{GuideURL: "https://example.com/l/t/1/guide"}
	sec := GuestGuideBlocks("en", g, GuideBlockSecondary, false)
	html := strings.Join(sec.Blocks, "")
	if !strings.Contains(html, "border:1.5px solid") {
		t.Fatal("bordered callout")
	}
	if !strings.Contains(html, "border:2px solid "+BrandAction) {
		t.Fatal("outlined terracotta button border")
	}
	if !strings.Contains(html, "background:"+Surface) {
		t.Fatal("outlined button white background")
	}
}

func TestResolveGuestGuideRejectsBadExternal(t *testing.T) {
	if g := ResolveGuestGuide("https://x.test", "tok", 1, "http://bad.example/x", "", false); g != nil {
		t.Fatal("http external rejected")
	}
}

func TestBuildDoorCodeWithGuideOmitsEntryCodes(t *testing.T) {
	out := BuildDoorCode("https://example.com", DoorCodeInput{
		Lang: "en", PropertyName: "Flat", Checkin: "14:00", Checkout: "10:00",
		Guide: &GuestGuide{GuideURL: "https://example.com/l/t/1/guide"},
	})
	for _, bad := range []string{"{{entry_code", "Gate:", "Garage:"} {
		if strings.Contains(out.HTML, bad) || strings.Contains(out.Text, bad) {
			t.Fatalf("unexpected %q in door code mail", bad)
		}
	}
	if !strings.Contains(out.HTML, BrandAction) {
		t.Fatal("guide button in door code mail")
	}
}

func TestBuildClaimPlainTextGuideBeforeFooter(t *testing.T) {
	out := BuildClaim("https://example.com", ClaimInput{
		Lang: "en", PropertyName: "Flat", Dates: "01.06 – 05.06", Link: "https://example.com/l/t/1/claim",
		Guide: &GuestGuide{GuideURL: "https://example.com/l/t/1/guide"},
	})
	guide := strings.Index(out.Text, "Your guide")
	dash := strings.Index(out.Text, "\n--\n")
	if guide < 0 || dash < 0 || guide > dash {
		t.Fatalf("guide must precede footer; guide=%d dash=%d\n%s", guide, dash, out.Text)
	}
}

func TestBuildClaimWithGuideNoSecrets(t *testing.T) {
	out := BuildClaim("https://example.com", ClaimInput{
		Lang: "en", PropertyName: "Flat", Dates: "01.06 – 05.06", Link: "https://example.com/l/t/1/claim",
		Guide: &GuestGuide{GuideURL: "https://example.com/l/t/1/guide"},
	})
	for _, bad := range []string{"{{entry_code", "doorCodeMarker", "1111", "PIN:"} {
		if strings.Contains(out.HTML, bad) {
			t.Fatalf("leak %q", bad)
		}
	}
	if !strings.Contains(out.HTML, "border:1.5px solid") {
		t.Fatal("secondary guide callout expected under claim CTA")
	}
}

func TestGuestGuideBlocksBeforeClaimExternalOnlyNoDuplicate(t *testing.T) {
	g := &GuestGuide{ExternalURL: "https://www.notion.so/x", ExternalHost: "www.notion.so", GuideLive: true}
	sec := GuestGuideBlocks("en", g, GuideBlockPrimary, true)
	html := strings.Join(sec.Blocks, "")
	if strings.Count(html, "www.notion.so/x") != 1 {
		t.Fatalf("external-only before claim must not duplicate link: %s", html)
	}
}

func TestGuestGuideBlocksBeforeClaimQRPlusExternalQuietLink(t *testing.T) {
	g := &GuestGuide{
		QRGuideURL:   "https://example.com/g/qrtok",
		ExternalURL:  "https://www.notion.so/x",
		ExternalHost: "www.notion.so",
		GuideLive:    true,
	}
	sec := GuestGuideBlocks("en", g, GuideBlockPrimary, true)
	html := strings.Join(sec.Blocks, "")
	if !strings.Contains(html, `href="https://example.com/g/qrtok"`) {
		t.Fatal("primary QR link")
	}
	if !strings.Contains(html, `href="https://www.notion.so/x"`) {
		t.Fatal("quiet external link expected when primary is QR")
	}
}

func TestGuestGuideBlocksBeforeClaimUsesQRGuide(t *testing.T) {
	g := &GuestGuide{
		GuideURL:   "https://example.com/l/t/1/guide",
		QRGuideURL: "https://example.com/g/qrtok",
		GuideLive:  true,
	}
	sec := GuestGuideBlocks("en", g, GuideBlockSecondary, true)
	html := strings.Join(sec.Blocks, "")
	if !strings.Contains(html, `href="https://example.com/g/qrtok"`) {
		t.Fatalf("expected public QR guide link, got %s", html)
	}
	secDone := GuestGuideBlocks("en", g, GuideBlockPrimary, false)
	htmlDone := strings.Join(secDone.Blocks, "")
	if !strings.Contains(htmlDone, `href="https://example.com/l/t/1/guide"`) {
		t.Fatalf("completed stay should use stay guide: %s", htmlDone)
	}
}

func TestBuildClaimBeforeClaimUsesQRGuide(t *testing.T) {
	out := BuildClaim("https://example.com", ClaimInput{
		Lang: "en", PropertyName: "Flat", Dates: "01.06", Link: "https://example.com/l/t/1/claim",
		Guide: &GuestGuide{
			GuideURL: "https://example.com/l/t/1/guide", QRGuideURL: "https://example.com/g/qrtok", GuideLive: true,
		},
	})
	if !strings.Contains(out.HTML, "/g/qrtok") {
		t.Fatal("unclaimed claim should link public guide")
	}
}

func TestBuildReminderGuestWithGuide(t *testing.T) {
	exp := 2
	out := BuildReminderGuest("https://example.com", ReminderGuestInput{
		Lang: "en", PropertyName: "Flat", StayURL: "https://example.com/l/t/1",
		Filled: 1, Expected: &exp,
		Guide: &GuestGuide{ExternalURL: "https://www.notion.so/x", ExternalHost: "www.notion.so"},
	})
	if !strings.Contains(out.HTML, "www.notion.so") {
		t.Fatal("guide in reminder")
	}
	if strings.Contains(out.HTML, "{{entry_code") {
		t.Fatal("entry code marker in reminder")
	}
}
