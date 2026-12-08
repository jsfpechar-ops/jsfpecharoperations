package pms

import (
	"encoding/json"
	"time"
)

// CompressAvailability merges consecutive single-day updates with identical values
// into closed ranges. Days before today (YYYY-MM-DD) are dropped; an empty today disables that filter.
func CompressAvailability(days []AvailabilityUpdate, today string) []AvailabilityUpdate {
	return compressRuns(days, today, func(a *AvailabilityUpdate) (*string, *string) {
		return &a.DateFrom, &a.DateTo
	})
}

// CompressRestrictions merges consecutive single-day restriction updates whose
// values are identical, keeping nil (omitted) fields nil in the output.
func CompressRestrictions(days []RestrictionUpdate, today string) []RestrictionUpdate {
	return compressRuns(days, today, func(r *RestrictionUpdate) (*string, *string) {
		return &r.DateFrom, &r.DateTo
	})
}

func compressRuns[T any](in []T, today string, span func(*T) (*string, *string)) []T {
	out := make([]T, 0, len(in))
	lastKey := ""
	for _, item := range in {
		from, to := span(&item)
		if *to == "" {
			*to = *from
		}
		if today != "" {
			if *to < today {
				continue
			}
			if *from < today {
				*from = today
			}
		}
		key := valueKey(item, span)
		if n := len(out); n > 0 && key != "" && key == lastKey {
			_, prevTo := span(&out[n-1])
			if nextDay(*prevTo) == *from {
				*prevTo = *to
				continue
			}
		}
		out = append(out, item)
		lastKey = key
	}
	return out
}

func valueKey[T any](v T, span func(*T) (*string, *string)) string {
	c := v
	from, to := span(&c)
	*from, *to = "", ""
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

func nextDay(date string) string {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}
