package doorcodes

import "testing"

func TestCodeBelongsToStay(t *testing.T) {
	live := Reservation{
		ID:                  1,
		ApartmentID:         10,
		Status:              "active",
		UnitAssignmentState: "assigned",
	}
	row := &doorCode{ApartmentID: 10, State: StateIssued}

	cases := []struct {
		name string
		res  Reservation
		row  *doorCode
		want bool
	}{
		{name: "nil row", res: live, row: nil, want: false},
		{name: "matching unit", res: live, row: row, want: true},
		{
			name: "unit move mismatch",
			res:  Reservation{ID: 1, ApartmentID: 11, Status: "active", UnitAssignmentState: "assigned"},
			row:  &doorCode{ApartmentID: 10},
			want: false,
		},
		{
			name: "cancelled stay",
			res:  Reservation{ID: 1, ApartmentID: 10, Status: "cancelled", UnitAssignmentState: "assigned"},
			row:  row,
			want: false,
		},
		{
			name: "archived stay",
			res:  func() Reservation { s := "2026-01-01"; r := live; r.ArchivedAt = &s; return r }(),
			row:  row,
			want: false,
		},
		{
			name: "unassigned overflow",
			res:  Reservation{ID: 1, ApartmentID: 10, Status: "active", UnitAssignmentState: "unassigned"},
			row:  row,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeBelongsToStay(tc.res, tc.row); got != tc.want {
				t.Fatalf("codeBelongsToStay() = %v, want %v", got, tc.want)
			}
		})
	}
}
