package guidemail

import (
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

func TestResolveExternalOnlyStillBuildsStayURL(t *testing.T) {
	g := mailnotify.ResolveGuestGuide("https://public.example", "staytok", 42, "https://www.notion.so/page", "", false)
	if g == nil || g.GuideURL != "" {
		t.Fatalf("unexpected %+v", g)
	}
	if !strings.HasPrefix(g.StayURL, "https://public.example/l/staytok/42") {
		t.Fatalf("stay %q", g.StayURL)
	}
}
