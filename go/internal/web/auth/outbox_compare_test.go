package auth

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// outboxRowsEqual compares email_outbox golden rows strictly on every column
// and every JSON payload key except "html", where it verifies the upgraded
// RenderShell markers (alt="UbyHost", zero raw placeholders) instead of legacy
// Python HTML bytes.
func outboxRowsEqual(t *testing.T, got, want [][]*string, payloadCol int) bool {
	t.Helper()
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		gr, wr := got[i], want[i]
		if len(gr) != len(wr) {
			return false
		}
		for c := range gr {
			if c == payloadCol {
				if !outboxPayloadEqual(t, gr[c], wr[c]) {
					return false
				}
				continue
			}
			if !reflect.DeepEqual(gr[c], wr[c]) {
				return false
			}
		}
	}
	return true
}

func outboxPayloadEqual(t *testing.T, got, want *string) bool {
	t.Helper()
	if got == nil || want == nil {
		return got == want
	}
	if *got == *want {
		return true
	}
	var gp, wp map[string]any
	if err := json.Unmarshal([]byte(*got), &gp); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(*want), &wp); err != nil {
		return false
	}
	gHTML, ok := gp["html"].(string)
	if !ok || !strings.Contains(gHTML, `alt="UbyHost"`) || strings.Contains(gHTML, "%(") {
		t.Errorf("email_outbox payload html failed RenderShell check")
		return false
	}
	delete(gp, "html")
	delete(wp, "html")
	return reflect.DeepEqual(gp, wp)
}
