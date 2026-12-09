package channex

import "github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"

// ImportPlan lists the Channex IDs a post-OAuth import maps for one property. It is built
// from provider metadata only (IDs), never from booking or guest data.
type ImportPlan struct {
	PropertyID  string
	RoomTypeIDs []string
	RatePlanIDs []string
}

// PlanAutoImport keeps the rate plans of propertyID, de-duplicated and in input order.
// Rate plans of other properties and plans without an ID are ignored.
func PlanAutoImport(propertyID string, ratePlans []pms.RatePlan) ImportPlan {
	plan := ImportPlan{PropertyID: propertyID}
	seenRoomTypes := map[string]bool{}
	seenRatePlans := map[string]bool{}
	for _, rp := range ratePlans {
		if rp.PropertyID != propertyID || rp.ID == "" {
			continue
		}
		if !seenRatePlans[rp.ID] {
			seenRatePlans[rp.ID] = true
			plan.RatePlanIDs = append(plan.RatePlanIDs, rp.ID)
		}
		if rp.RoomTypeID != "" && !seenRoomTypes[rp.RoomTypeID] {
			seenRoomTypes[rp.RoomTypeID] = true
			plan.RoomTypeIDs = append(plan.RoomTypeIDs, rp.RoomTypeID)
		}
	}
	return plan
}
