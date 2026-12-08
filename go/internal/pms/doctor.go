package pms

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	doctorMaxPending     = 50
	doctorSampleDays     = 7
	doctorStaleOutboxAge = time.Hour
	doctorMaxSpanDays    = 366
	doctorDayLayout      = "2006-01-02"
	doctorTimeLayout     = "2006-01-02T15:04:05-07:00"
)

// DoctorCheck is one line of the `pms doctor` report. Details name apartments and
// days only, never guest data and never provider error text.
type DoctorCheck struct {
	Name   string
	OK     bool
	Detail string
}

type DoctorReport struct {
	OK     bool
	Checks []DoctorCheck
}

// DoctorStore is the read model RunDoctor needs. PGStore implements it.
type DoctorStore interface {
	ListMappedProperties(ctx context.Context) ([]PropertyMapRecord, error)
	SampleCalendarDays(ctx context.Context, apartmentID int64, from, to string) ([]CalendarDayRecord, error)
	CountStaleOutbox(ctx context.Context, staleBefore string) (int, error)
}

// DoctorReadbackProvider is the live side. channex.Client satisfies it.
type DoctorReadbackProvider interface {
	ListBookingRevisionsFeed(ctx context.Context, propertyID string) ([]BookingRevision, error)
	GetAvailability(ctx context.Context, propertyID, dateFrom, dateTo string) ([]AvailabilityUpdate, error)
	GetRestrictions(ctx context.Context, propertyID, dateFrom, dateTo string, fields []string) ([]RestrictionUpdate, error)
}

// RunDoctor returns a failed check for a provider error, because that is what the
// operator needs to see. It returns err only when the local store cannot be read.
func RunDoctor(ctx context.Context, store DoctorStore, prov DoctorReadbackProvider, now time.Time) (DoctorReport, error) {
	props, err := store.ListMappedProperties(ctx)
	if err != nil {
		return DoctorReport{}, err
	}
	checks := []DoctorCheck{checkMappings(props), checkFeed(ctx, prov, props)}
	for _, p := range props {
		if !mappingComplete(p) {
			continue
		}
		rc, err := checkReadback(ctx, store, prov, p, now)
		if err != nil {
			return DoctorReport{}, err
		}
		checks = append(checks, rc...)
	}
	staleBefore := now.UTC().Add(-doctorStaleOutboxAge).Format(doctorTimeLayout)
	stale, err := store.CountStaleOutbox(ctx, staleBefore)
	if err != nil {
		return DoctorReport{}, err
	}
	checks = append(checks, DoctorCheck{Name: "outbox", OK: stale == 0,
		Detail: fmt.Sprintf("%d failed or stale ARI rows", stale)})
	rep := DoctorReport{OK: true, Checks: checks}
	for _, c := range checks {
		if !c.OK {
			rep.OK = false
		}
	}
	return rep, nil
}

func mappingComplete(p PropertyMapRecord) bool {
	return p.ExternalPropertyID != "" && p.ExternalRoomTypeID != "" && p.ExternalRatePlanID != ""
}

func checkMappings(props []PropertyMapRecord) DoctorCheck {
	var bad []string
	for _, p := range props {
		if !mappingComplete(p) {
			bad = append(bad, fmt.Sprintf("apartment %d", p.ApartmentID))
		}
	}
	if len(bad) > 0 {
		return DoctorCheck{Name: "mappings",
			Detail: fmt.Sprintf("%d unmapped: %s", len(bad), strings.Join(bad, ", "))}
	}
	return DoctorCheck{Name: "mappings", OK: true,
		Detail: fmt.Sprintf("%d active mappings complete", len(props))}
}

func checkFeed(ctx context.Context, prov DoctorReadbackProvider, props []PropertyMapRecord) DoctorCheck {
	seen := map[string]bool{}
	pending := 0
	for _, p := range props {
		if p.ExternalPropertyID == "" || seen[p.ExternalPropertyID] {
			continue
		}
		seen[p.ExternalPropertyID] = true
		revs, err := prov.ListBookingRevisionsFeed(ctx, p.ExternalPropertyID)
		if err != nil {
			return DoctorCheck{Name: "feed", Detail: "booking feed unreachable"}
		}
		pending += len(revs)
	}
	return DoctorCheck{Name: "feed", OK: pending <= doctorMaxPending,
		Detail: fmt.Sprintf("%d pending revisions (limit %d)", pending, doctorMaxPending)}
}

func checkReadback(ctx context.Context, store DoctorStore, prov DoctorReadbackProvider, p PropertyMapRecord, now time.Time) ([]DoctorCheck, error) {
	from := now.UTC().Truncate(24 * time.Hour)
	to := from.AddDate(0, 0, doctorSampleDays-1)
	fromS, toS := from.Format(doctorDayLayout), to.Format(doctorDayLayout)
	local, err := store.SampleCalendarDays(ctx, p.ApartmentID, fromS, toS)
	if err != nil {
		return nil, err
	}
	days := make([]string, 0, len(local))
	avail := make(map[string]int64, len(local))
	rate := make(map[string]int64, len(local))
	for _, d := range local {
		days = append(days, d.Day)
		avail[d.Day] = int64(d.Availability)
		rate[d.Day] = d.PriceMinor
	}
	return []DoctorCheck{
		checkAvailabilityReadback(ctx, prov, p, days, avail, fromS, toS),
		checkRateReadback(ctx, prov, p, days, rate, fromS, toS),
	}, nil
}

func checkAvailabilityReadback(ctx context.Context, prov DoctorReadbackProvider, p PropertyMapRecord, days []string, local map[string]int64, from, to string) DoctorCheck {
	name := fmt.Sprintf("availability:apartment:%d", p.ApartmentID)
	updates, err := prov.GetAvailability(ctx, p.ExternalPropertyID, from, to)
	if err != nil {
		return DoctorCheck{Name: name, Detail: "availability readback unreachable"}
	}
	live := map[string]int64{}
	for _, u := range updates {
		if u.RoomTypeID != p.ExternalRoomTypeID {
			continue
		}
		_ = expandDoctorDays(u.DateFrom, u.DateTo, func(d string) { live[d] = int64(u.Availability) })
	}
	return compareDoctorDays(name, "availability", days, local, live)
}

func checkRateReadback(ctx context.Context, prov DoctorReadbackProvider, p PropertyMapRecord, days []string, local map[string]int64, from, to string) DoctorCheck {
	name := fmt.Sprintf("rate:apartment:%d", p.ApartmentID)
	updates, err := prov.GetRestrictions(ctx, p.ExternalPropertyID, from, to, []string{"rate"})
	if err != nil {
		return DoctorCheck{Name: name, Detail: "rate readback unreachable"}
	}
	live := map[string]int64{}
	for _, u := range updates {
		if u.RatePlanID != p.ExternalRatePlanID || u.Rate == nil {
			continue
		}
		_ = expandDoctorDays(u.DateFrom, u.DateTo, func(d string) { live[d] = *u.Rate })
	}
	return compareDoctorDays(name, "rate", days, local, live)
}

// compareDoctorDays fails on the first sampled day whose live value is missing or differs.
func compareDoctorDays(name, label string, days []string, local, live map[string]int64) DoctorCheck {
	for _, d := range days {
		got, ok := live[d]
		if !ok {
			return DoctorCheck{Name: name, Detail: fmt.Sprintf("%s drift on %s: no live value", label, d)}
		}
		if got != local[d] {
			return DoctorCheck{Name: name, Detail: fmt.Sprintf("%s drift on %s: local %d, live %d", label, d, local[d], got)}
		}
	}
	return DoctorCheck{Name: name, OK: true, Detail: fmt.Sprintf("%d days match live %s", len(days), label)}
}

func expandDoctorDays(from, to string, fn func(day string)) error {
	start, err := time.Parse(doctorDayLayout, from)
	if err != nil {
		return err
	}
	end, err := time.Parse(doctorDayLayout, to)
	if err != nil {
		return err
	}
	for i, d := 0, start; !d.After(end) && i < doctorMaxSpanDays; i, d = i+1, d.AddDate(0, 0, 1) {
		fn(d.Format(doctorDayLayout))
	}
	return nil
}
