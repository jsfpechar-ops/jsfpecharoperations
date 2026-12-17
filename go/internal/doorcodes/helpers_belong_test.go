package doorcodes

import "testing"

func TestCodeBelongsToStay(t *testing.T) {
	live := Reservation{
		Status:              "active",
		ApartmentID:         10,
		UnitAssignmentState: "assigned",
	}
	row := &doorCode{ApartmentID: 10}

	if !codeBelongsToStay(live, row) {
		t.Fatal("matching apartment on a live stay must belong")
	}

	moved := live
	moved.ApartmentID = 20
	if codeBelongsToStay(moved, row) {
		t.Fatal("door_code row for the old unit must not belong after a move")
	}

	unassigned := live
	unassigned.ApartmentID = 20
	unassigned.UnitAssignmentState = "unassigned"
	if codeBelongsToStay(unassigned, row) {
		t.Fatal("unassigned stay must not expose a bound code")
	}

	cancelled := live
	cancelled.Status = "cancelled"
	if codeBelongsToStay(cancelled, row) {
		t.Fatal("cancelled stay must not belong")
	}

	if codeBelongsToStay(live, nil) {
		t.Fatal("nil row must not belong")
	}
}