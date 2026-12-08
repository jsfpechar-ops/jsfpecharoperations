package pms

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var doctorNow = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

type fakeDoctorStore struct {
	props []PropertyMapRecord
	days  []CalendarDayRecord
	stale int
}

func (f *fakeDoctorStore) ListMappedProperties(context.Context) ([]PropertyMapRecord, error) {
	return f.props, nil
}

func (f *fakeDoctorStore) SampleCalendarDays(context.Context, int64, string, string) ([]CalendarDayRecord, error) {
	return f.days, nil
}

func (f *fakeDoctorStore) CountStaleOutbox(context.Context, string) (int, error) {
	return f.stale, nil
}

type fakeDoctorProv struct {
	feedErr error
	feed    []BookingRevision
	avail   []AvailabilityUpdate
	rates   []RestrictionUpdate
}

func (f *fakeDoctorProv) ListBookingRevisionsFeed(context.Context, string) ([]BookingRevision, error) {
	return f.feed, f.feedErr
}

func (f *fakeDoctorProv) GetAvailability(context.Context, string, string, string) ([]AvailabilityUpdate, error) {
	return f.avail, nil
}

func (f *fakeDoctorProv) GetRestrictions(context.Context, string, string, string, []string) ([]RestrictionUpdate, error) {
	return f.rates, nil
}

func doctorInt64(v int64) *int64 { return &v }

// healthyDoctorFixture returns one mapped apartment whose live readback matches the
// seven sampled local days exactly.
func healthyDoctorFixture() (*fakeDoctorStore, *fakeDoctorProv) {
	store := &fakeDoctorStore{props: []PropertyMapRecord{{
		ApartmentID: 7, Status: "active", ExternalPropertyID: "p1",
		ExternalRoomTypeID: "rt1", ExternalRatePlanID: "rp1",
	}}}
	prov := &fakeDoctorProv{}
	for i := 0; i < doctorSampleDays; i++ {
		day := doctorNow.AddDate(0, 0, i).Format(doctorDayLayout)
		store.days = append(store.days, CalendarDayRecord{ApartmentID: 7, Day: day, Availability: 2, PriceMinor: 150000})
		prov.avail = append(prov.avail, AvailabilityUpdate{PropertyID: "p1", RoomTypeID: "rt1", DateFrom: day, DateTo: day, Availability: 2})
		prov.rates = append(prov.rates, RestrictionUpdate{PropertyID: "p1", RatePlanID: "rp1", DateFrom: day, DateTo: day, Rate: doctorInt64(150000)})
	}
	return store, prov
}

func runDoctorForTest(t *testing.T, store DoctorStore, prov DoctorReadbackProvider) DoctorReport {
	t.Helper()
	rep, err := RunDoctor(context.Background(), store, prov, doctorNow)
	if err != nil {
		t.Fatalf("RunDoctor: %v", err)
	}
	return rep
}

func doctorCheckNamed(t *testing.T, rep DoctorReport, name string) DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, rep.Checks)
	return DoctorCheck{}
}

func TestRunDoctorHealthyPasses(t *testing.T) {
	store, prov := healthyDoctorFixture()
	rep := runDoctorForTest(t, store, prov)
	if !rep.OK {
		t.Fatalf("healthy report failed: %+v", rep.Checks)
	}
	for _, c := range rep.Checks {
		if !c.OK {
			t.Errorf("check %s failed: %s", c.Name, c.Detail)
		}
	}
}

func TestRunDoctorDetectsAvailabilityDrift(t *testing.T) {
	store, prov := healthyDoctorFixture()
	prov.avail[2].Availability = 1
	rep := runDoctorForTest(t, store, prov)
	c := doctorCheckNamed(t, rep, "availability:apartment:7")
	if rep.OK || c.OK || !strings.Contains(c.Detail, "availability drift on") {
		t.Fatalf("want availability drift, got ok=%v report=%+v", rep.OK, c)
	}
	if !doctorCheckNamed(t, rep, "rate:apartment:7").OK {
		t.Error("rate check should still pass when only availability drifted")
	}
}

func TestRunDoctorDetectsRateDrift(t *testing.T) {
	store, prov := healthyDoctorFixture()
	prov.rates[3].Rate = doctorInt64(149000)
	rep := runDoctorForTest(t, store, prov)
	c := doctorCheckNamed(t, rep, "rate:apartment:7")
	if rep.OK || c.OK || !strings.Contains(c.Detail, "rate drift on") {
		t.Fatalf("want rate drift, got ok=%v check=%+v", rep.OK, c)
	}
}

func TestRunDoctorDetectsUnmappedProperty(t *testing.T) {
	store, prov := healthyDoctorFixture()
	store.props[0].ExternalRatePlanID = ""
	rep := runDoctorForTest(t, store, prov)
	c := doctorCheckNamed(t, rep, "mappings")
	if rep.OK || c.OK || !strings.Contains(c.Detail, "apartment 7") {
		t.Fatalf("want unmapped apartment 7, got %+v", c)
	}
}

func TestRunDoctorDetectsStaleOutbox(t *testing.T) {
	store, prov := healthyDoctorFixture()
	store.stale = 3
	rep := runDoctorForTest(t, store, prov)
	c := doctorCheckNamed(t, rep, "outbox")
	if rep.OK || c.OK {
		t.Fatalf("want stale outbox failure, got %+v", c)
	}
}

func TestRunDoctorDetectsUnreachableFeed(t *testing.T) {
	store, prov := healthyDoctorFixture()
	prov.feedErr = errors.New("connection refused with key abc123")
	rep := runDoctorForTest(t, store, prov)
	c := doctorCheckNamed(t, rep, "feed")
	if rep.OK || c.OK {
		t.Fatalf("want feed failure, got %+v", c)
	}
	if strings.Contains(c.Detail, "abc123") {
		t.Errorf("provider error text leaked into report: %q", c.Detail)
	}
}
