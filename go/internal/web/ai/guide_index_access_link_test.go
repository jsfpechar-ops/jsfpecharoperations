package ai

import (
	"strings"
	"testing"
)

func TestGuideIndexAccessLinkAlwaysOn(t *testing.T) {
	w := newGuideCardWorld(t)
	body := guideTestDo(t, w.mux, "GET", w.path(""), w.host, nil).Body.String()
	if !strings.Contains(body, "/access") {
		t.Fatal("missing access link on guide index")
	}
}
