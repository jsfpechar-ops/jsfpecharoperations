package pmscal

import (
	"encoding/json"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestPriceOnlyEditNeverReopensBlockedOrStopSellNight(t *testing.T) {
	win := Window{
		RatePlanID: 7,
		Map:        Mapping{PropertyID: "ext-p1", RoomTypeID: "ext-rt1", RatePlanID: "ext-rp1"},
		Defaults:   DayState{Availability: 1, PriceMinor: 200000, MinStay: 1},
		Days: map[string]DayState{
			"2026-12-10": {Availability: 0, PriceMinor: 200000, MinStay: 3, StopSell: true},
			"2026-12-11": {Availability: 1, PriceMinor: 200000, MinStay: 2, StopSell: false},
		},
	}
	newPrice := int64(2900)
	edit := ARIEdit{
		ApartmentID: 1,
		From:        "2026-12-10",
		To:          "2026-12-11",
		PriceMajor:  &newPrice,
		// Availability, MinStay, CTA, CTD, StopSell are ALL nil ("unchanged")!
	}
	w, err := planARI(win, edit, "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Rows) != 2 {
		t.Fatalf("expected 2 merged day rows, got %d", len(w.Rows))
	}
	// Night 1 MUST remain blocked & stop_sell=true & min_stay=3!
	if w.Rows[0].State.Availability != 0 || !w.Rows[0].State.StopSell || w.Rows[0].State.MinStay != 3 || w.Rows[0].State.PriceMinor != 290000 {
		t.Fatalf("blocked night was corrupted by price-only edit: %+v", w.Rows[0].State)
	}
	// Night 2 keeps its own Availability=1 & MinStay=2!
	if w.Rows[1].State.Availability != 1 || w.Rows[1].State.StopSell || w.Rows[1].State.MinStay != 2 || w.Rows[1].State.PriceMinor != 290000 {
		t.Fatalf("open night was corrupted by price-only edit: %+v", w.Rows[1].State)
	}
	// Outbox must contain ONLY 1 restrictions row (rate only) and ZERO availability rows!
	if len(w.Outbox) != 1 || w.Outbox[0].Kind != ariKindRestr {
		t.Fatalf("outbox = %+v, want 1 restrictions row only", w.Outbox)
	}
	var ups []pms.RestrictionUpdate
	if err := json.Unmarshal([]byte(w.Outbox[0].Payload), &ups); err != nil || len(ups) != 1 {
		t.Fatalf("decode restrictions: %v %+v", err, ups)
	}
	if ups[0].Rate == nil || *ups[0].Rate != 290000 || ups[0].MinStayArrival != nil || ups[0].StopSell != nil || ups[0].ClosedToArrival != nil {
		t.Fatalf("restrictions payload clobbered untouched fields: %+v", ups[0])
	}
}
