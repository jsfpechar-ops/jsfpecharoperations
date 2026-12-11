package layout

import (
	"reflect"
	"sort"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/team"
)

func labels(links []navLink) []string {
	out := make([]string, 0, len(links))
	for _, l := range links {
		out = append(out, l.Label)
	}
	return out
}

func hiddenHrefs(hidden map[string]bool) []string {
	out := make([]string, 0, len(hidden))
	for href := range hidden {
		out = append(out, href)
	}
	sort.Strings(out)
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
	want := []string{"Today", "Properties", "Messages", "Calendar", "Stays", "Stay fees"}
	if !reflect.DeepEqual(labels(got), want) {
		t.Fatalf("labels = %v, want %v", labels(got), want)
	}
	if got[2].Count != "4" {
		t.Fatalf("inbox count = %q, want 4", got[2].Count)
	}
	if got[2].Href != "/inbox" {
		t.Fatalf("inbox href = %q, want /inbox", got[2].Href)
	}
	for i, l := range got {
		if i != 2 && l.Count != "" {
			t.Fatalf("link %q has count %q, want none", l.Label, l.Count)
		}
	}
}

func TestUltraSideNavNoBadgeWhenZero(t *testing.T) {
	if got := UltraSideNav(true, 0); got[2].Count != "" {
		t.Fatalf("inbox count with zero badge = %q, want empty", got[2].Count)
	}
}

func TestUltraPhoneTabsFiveSlots(t *testing.T) {
	got := UltraPhoneTabs(true)
	want := []string{"Today", "Messages", "Calendar", "Properties", "More"}
	if !reflect.DeepEqual(labels(got), want) {
		t.Fatalf("phone labels = %v, want %v", labels(got), want)
	}
}

func TestUltraNavUsesTranslatorWithFallback(t *testing.T) {
	cs := map[string]string{"nav.today": "Dnes", "nav.ultra_messages": "Zprávy"}
	tr := func(k string) string { return cs[k] }
	got := UltraSideNavWith(true, 0, tr)
	if got[0].Label != "Dnes" || got[2].Label != "Zprávy" {
		t.Fatalf("translated labels = %q, %q", got[0].Label, got[2].Label)
	}
	if got[3].Label != "Calendar" {
		t.Fatalf("untranslated key fell back to %q, want Calendar", got[3].Label)
	}
	phone := UltraPhoneTabsWith(true, tr)
	if phone[0].Label != "Dnes" {
		t.Fatalf("phone translated label = %q, want Dnes", phone[0].Label)
	}
}

func TestDelegatedNavHiddenByRole(t *testing.T) {
	manager := []string{"/", "/apartments", "/channels", "/cleaning", "/guide", "/invoices", "/reservations", "/settings", "/stay-fees", "/team"}
	reception := append([]string{"/inbox/settings", "/statements"}, manager...)
	sort.Strings(reception)
	cases := []struct {
		name, role string
		want       []string
	}{
		{"manager", team.RoleManager, manager},
		{"reception", team.RoleReception, reception},
	}
	for _, c := range cases {
		if got := hiddenHrefs(delegatedNavHidden(c.role)); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s hidden = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUltraNavOwnerSeesFullNav(t *testing.T) {
	side := labels(UltraSideNavFor(true, 0, nil, nil))
	if want := []string{"Today", "Properties", "Messages", "Calendar", "Stays", "Stay fees"}; !reflect.DeepEqual(side, want) {
		t.Fatalf("owner side nav = %v, want %v", side, want)
	}
	phone := labels(UltraPhoneTabsFor(true, nil, nil))
	if want := []string{"Today", "Messages", "Calendar", "Properties", "More"}; !reflect.DeepEqual(phone, want) {
		t.Fatalf("owner phone tabs = %v, want %v", phone, want)
	}
}

func TestUltraNavDelegatedRolesSeeOnlyPermittedLinks(t *testing.T) {
	for _, role := range []string{team.RoleManager, team.RoleReception} {
		hidden := delegatedNavHidden(role)
		side := UltraSideNavFor(true, 2, nil, hidden)
		if want := []string{"Messages", "Calendar"}; !reflect.DeepEqual(labels(side), want) {
			t.Fatalf("%s side nav = %v, want %v", role, labels(side), want)
		}
		if side[0].Count != "2" {
			t.Fatalf("%s inbox count = %q, want 2", role, side[0].Count)
		}
		if want := []string{"Messages", "Calendar", "More"}; !reflect.DeepEqual(labels(UltraPhoneTabsFor(true, nil, hidden)), want) {
			t.Fatalf("%s phone tabs = %v, want %v", role, labels(UltraPhoneTabsFor(true, nil, hidden)), want)
		}
	}
}
