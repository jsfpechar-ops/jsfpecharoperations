package apartmententrycode

import "testing"

func TestTypeLabel(t *testing.T) {
	tFunc := func(k string) string { return "L:" + k }
	if got := TypeLabel(tFunc, "gate", ""); got != "L:entry_code.type.gate" {
		t.Fatalf("gate: %q", got)
	}
	if got := TypeLabel(tFunc, "other", "Side gate"); got != "Side gate" {
		t.Fatalf("other custom: %q", got)
	}
}
