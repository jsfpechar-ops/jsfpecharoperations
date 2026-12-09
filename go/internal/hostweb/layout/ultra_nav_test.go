package layout

import (
	"reflect"
	"testing"
)

func labels(links []navLink) []string {
	out := make([]string, 0, len(links))
	for _, l := range links {
		out = append(out, l.Label)
	}
	return out
}

func TestUltraNavHiddenWithoutPMS(t *testing.T) {
	if got := UltraSideNav(false, 3); got != nil {
		t.Fatalf("side nav without PMS = %v, want nil", labels(got))
	}
	if got := UltraPhoneTabs(false); got != nil {
		t.Fatalf("phone tabs without PMS = %v, want nil", labels(got))
	}
	if got := UltraSideNavWith(false, 0, func(k string) string { return "x" }); got != nil {
		t.Fatalf("translated side nav without PMS = %v, want nil", labels(got))
	}
}

func TestUltraSideNavOrderAndBadge(t *testing.T) {
	got := UltraSideNav(true, 4)
	want := []string{"Today", "Inbox", "Calendar", "Stays", "Properties", "Channels", "Cleaning", "Stay fees"}
	if !reflect.DeepEqual(labels(got), want) {
		t.Fatalf("labels = %v, want %v", labels(got), want)
	}
	if got[1].Count != "4" {
		t.Fatalf("inbox count = %q, want 4", got[1].Count)
	}
	if got[1].Href != "/inbox" {
		t.Fatalf("inbox href = %q, want /inbox", got[1].Href)
	}
	for i, l := range got {
		if i != 1 && l.Count != "" {
			t.Fatalf("link %q has count %q, want none", l.Label, l.Count)
		}
	}
}

func TestUltraSideNavNoBadgeWhenZero(t *testing.T) {
	if got := UltraSideNav(true, 0); got[1].Count != "" {
		t.Fatalf("inbox count with zero badge = %q, want empty", got[1].Count)
	}
}

func TestUltraPhoneTabsFiveSlots(t *testing.T) {
	got := UltraPhoneTabs(true)
	want := []string{"Today", "Inbox", "Calendar", "Stays", "Menu"}
	if !reflect.DeepEqual(labels(got), want) {
		t.Fatalf("phone labels = %v, want %v", labels(got), want)
	}
}

func TestUltraNavUsesTranslatorWithFallback(t *testing.T) {
	cs := map[string]string{"nav.today": "Dnes", "nav.inbox": "Zprávy"}
	tr := func(k string) string { return cs[k] }
	got := UltraSideNavWith(true, 0, tr)
	if got[0].Label != "Dnes" || got[1].Label != "Zprávy" {
		t.Fatalf("translated labels = %q, %q", got[0].Label, got[1].Label)
	}
	if got[2].Label != "Calendar" {
		t.Fatalf("untranslated key fell back to %q, want Calendar", got[2].Label)
	}
	phone := UltraPhoneTabsWith(true, tr)
	if phone[0].Label != "Dnes" {
		t.Fatalf("phone translated label = %q, want Dnes", phone[0].Label)
	}
}
