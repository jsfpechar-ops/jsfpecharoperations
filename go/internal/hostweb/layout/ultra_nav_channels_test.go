package layout

import "testing"

func TestUltraNavHasNoChannelsLink(t *testing.T) {
	side := labels(UltraSideNavFor(true, 0, nil, nil))
	phone := labels(UltraPhoneTabsFor(true, nil, nil))
	for _, l := range append(side, phone...) {
		if l == "Channels" {
			t.Fatalf("Ultra navigation still links Channels: side=%v phone=%v", side, phone)
		}
	}
	for _, href := range ultraNavRoutes {
		if href == "/channels" {
			t.Fatal("/channels is still an Ultra shell route; Kanály lives under Properties")
		}
	}
}
