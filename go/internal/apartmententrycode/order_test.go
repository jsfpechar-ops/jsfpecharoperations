package apartmententrycode

import (
	"reflect"
	"testing"
)

func slotKinds(slots []Slot) []string {
	out := make([]string, len(slots))
	for i, s := range slots {
		if s.Door {
			out[i] = "DOOR"
			continue
		}
		out[i] = s.Row.CodeType
	}
	return out
}

func TestEntryCodeGuestOrder(t *testing.T) {
	rows := []Row{{3, "other"}, {2, "garage"}, {1, "gate"}, {1, "bike_room"}, {2, "gate"}, {1, "building_entrance"}}
	want := []string{"gate", "gate", "building_entrance", "DOOR", "garage", "bike_room", "other"}
	if got := slotKinds(EntryCodeGuestOrder(rows, true)); !reflect.DeepEqual(got, want) {
		t.Fatalf("with lock %v want %v", got, want)
	}
	wantNL := []string{"gate", "gate", "building_entrance", "garage", "bike_room", "other"}
	if got := slotKinds(EntryCodeGuestOrder(rows, false)); !reflect.DeepEqual(got, wantNL) {
		t.Fatalf("no lock %v want %v", got, wantNL)
	}
}

func TestEntryCodeGuestOrderCustomIgnoresUnknownKeys(t *testing.T) {
	rows := []Row{{1, "gate"}, {2, "garage"}}
	// "9" is not a slot; "door" without lock is ignored; remaining slots keep default tail order.
	got := slotKinds(EntryCodeGuestOrderCustom(rows, false, "9,door,2,1"))
	want := []string{"garage", "gate"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestEntryCodeGuestOrderCustomAndMove(t *testing.T) {
	rows := []Row{{1, "other"}, {2, "gate"}}
	// Default: gate (2), DOOR, other (1)
	def := EntryCodeGuestOrderCustom(rows, true, "")
	if got := slotKinds(def); !reflect.DeepEqual(got, []string{"gate", "DOOR", "other"}) {
		t.Fatalf("default order: %v", got)
	}
	// Move "1" (keybox/other) up above DOOR -> gate (2), other (1), DOOR
	ord := MoveSlot(rows, true, "", "1", "up")
	if ord != "2,1,door" {
		t.Fatalf("move 1 up: got %q, want %q", ord, "2,1,door")
	}
	// Move "1" up again -> other (1), gate (2), DOOR
	ord = MoveSlot(rows, true, ord, "1", "up")
	if ord != "1,2,door" {
		t.Fatalf("move 1 up again: got %q, want %q", ord, "1,2,door")
	}
	got := EntryCodeGuestOrderCustom(rows, true, ord)
	if kinds := slotKinds(got); !reflect.DeepEqual(kinds, []string{"other", "gate", "DOOR"}) {
		t.Fatalf("custom order kinds: %v", kinds)
	}
	// Deleting position 1 compacts "1,2,door" -> "1,door"
	if compacted := CompactOrder("1,2,door", 1); compacted != "1,door" {
		t.Fatalf("compact order: got %q, want %q", compacted, "1,door")
	}
}
