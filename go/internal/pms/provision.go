package pms

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
)

// ProvisionStore is the persistence surface provisioning needs. PGStore
// implements it; unit tests use an in-memory fake.
type ProvisionStore interface {
	GetWorkspace(ctx context.Context, ownerID int64, provider string) (WorkspaceRecord, error)
	UpsertWorkspace(ctx context.Context, rec WorkspaceRecord) error
	GetPropertyMap(ctx context.Context, ownerID, apartmentID int64, provider string) (PropertyMapRecord, error)
	UpsertPropertyMap(ctx context.Context, rec PropertyMapRecord) error
	UpsertDefaultRatePlan(ctx context.Context, rec RatePlanRecord) (int64, error)
}

// provisionLocks serializes concurrent provisioning attempts for the same
// apartment inside this process so two simultaneous connects cannot create
// duplicate Channex properties or room types.
var provisionLocks sync.Map

func lockProvision(key string) func() {
	v, _ := provisionLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ProvisionWorkspace returns the owner's provider group and creates it once.
// The provider call runs outside any DB transaction.
func ProvisionWorkspace(ctx context.Context, store ProvisionStore, prov Provider, ownerID int64, providerName, title string, now time.Time) (WorkspaceRecord, error) {
	rec, err := store.GetWorkspace(ctx, ownerID, providerName)
	if err == nil && rec.ExternalGroupID != "" {
		return rec, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return WorkspaceRecord{}, err
	}
	group, err := prov.CreateGroup(ctx, title)
	if err != nil {
		return WorkspaceRecord{}, err
	}
	ts := now.UTC().Format(time.RFC3339)
	rec = WorkspaceRecord{OwnerUserID: ownerID, Provider: providerName, ExternalGroupID: group.ID, CreatedAt: ts, UpdatedAt: ts}
	if err := store.UpsertWorkspace(ctx, rec); err != nil {
		return WorkspaceRecord{}, err
	}
	return rec, nil
}

// ProvisionApartment maps one apartment to a provider property, room type, and
// default rate plan step-by-step. Each remote UUID is persisted immediately
// after creation so a failure or retry resumes from the last completed step
// without creating duplicate remote objects.
func ProvisionApartment(ctx context.Context, store ProvisionStore, prov Provider, ownerID, apartmentID int64, providerName, title, currency, timezone string, maxAdults int, now time.Time) (PropertyMapRecord, error) {
	unlock := lockProvision(fmt.Sprintf("%s:%d:%d", providerName, ownerID, apartmentID))
	defer unlock()

	ts := now.UTC().Format(time.RFC3339)
	rec, err := store.GetPropertyMap(ctx, ownerID, apartmentID, providerName)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PropertyMapRecord{}, err
	}
	if err == nil && rec.ExternalPropertyID != "" && rec.ExternalRoomTypeID != "" && rec.ExternalRatePlanID != "" && rec.Status == "active" {
		return rec, nil
	}
	if errors.Is(err, ErrNotFound) {
		rec = PropertyMapRecord{
			ApartmentID: apartmentID, OwnerUserID: ownerID, Provider: providerName,
			Status: "pending", CreatedAt: ts, UpdatedAt: ts,
		}
	}

	ws, err := ProvisionWorkspace(ctx, store, prov, ownerID, providerName, title, now)
	if err != nil {
		return PropertyMapRecord{}, err
	}

	if rec.ExternalPropertyID == "" {
		prop, err := prov.CreateProperty(ctx, Property{GroupID: ws.ExternalGroupID, Title: title, Currency: currency, Timezone: timezone})
		if err != nil {
			return PropertyMapRecord{}, err
		}
		rec.ExternalPropertyID = prop.ID
		rec.UpdatedAt = ts
		if err := store.UpsertPropertyMap(ctx, rec); err != nil {
			return PropertyMapRecord{}, err
		}
	}

	if rec.ExternalRoomTypeID == "" {
		rt, err := prov.CreateRoomType(ctx, RoomType{PropertyID: rec.ExternalPropertyID, Title: title, Count: 1, MaxAdults: maxAdults})
		if err != nil {
			return PropertyMapRecord{}, err
		}
		rec.ExternalRoomTypeID = rt.ID
		rec.UpdatedAt = ts
		if err := store.UpsertPropertyMap(ctx, rec); err != nil {
			return PropertyMapRecord{}, err
		}
	}

	if rec.ExternalRatePlanID == "" {
		rp, err := prov.CreateRatePlan(ctx, RatePlan{PropertyID: rec.ExternalPropertyID, RoomTypeID: rec.ExternalRoomTypeID, Title: title, Currency: currency, Occupancy: maxAdults})
		if err != nil {
			return PropertyMapRecord{}, err
		}
		rec.ExternalRatePlanID = rp.ID
		rec.UpdatedAt = ts
	}

	if _, err := store.UpsertDefaultRatePlan(ctx, RatePlanRecord{
		OwnerUserID: ownerID, ApartmentID: apartmentID, Title: title, Currency: currency,
		ExternalRatePlanID: rec.ExternalRatePlanID, DefaultMinStay: 1, IsDefault: true, CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		return PropertyMapRecord{}, err
	}

	if rec.Status == "" {
		rec.Status = "pending"
	}
	switch {
	case rec.Status == "error" || rec.Status == "verifying":
		rec.Status = "verifying"
		rec.LastError = ""
	case rec.Status != "active" && statemachine.Allowed("pms_property_map.status", rec.Status, "active"):
		rec.Status = "active"
	}
	rec.UpdatedAt = ts
	if err := store.UpsertPropertyMap(ctx, rec); err != nil {
		return PropertyMapRecord{}, err
	}
	return rec, nil
}

// ReconnectEligible reports whether a map must be resumed with ReconnectApartmentAfterToken:
// a fully provisioned map already in error or verifying.
func ReconnectEligible(rec PropertyMapRecord) bool {
	return (rec.Status == "error" || rec.Status == "verifying") &&
		rec.ExternalPropertyID != "" && rec.ExternalRoomTypeID != "" && rec.ExternalRatePlanID != ""
}

// ReconnectApartmentAfterToken moves an errored or verifying map to verifying and
// bumps reconnect_gen so probe and push outcomes from an older generation are ignored.
// Call it only after the provider issued a one-time token. It never promotes to active.
func ReconnectApartmentAfterToken(ctx context.Context, store ProvisionStore, ownerID, apartmentID int64, providerName string, now time.Time) (PropertyMapRecord, error) {
	unlock := lockProvision(fmt.Sprintf("%s:%d:%d", providerName, ownerID, apartmentID))
	defer unlock()

	rec, err := store.GetPropertyMap(ctx, ownerID, apartmentID, providerName)
	if err != nil {
		return PropertyMapRecord{}, err
	}
	if !ReconnectEligible(rec) {
		return PropertyMapRecord{}, fmt.Errorf("pms: reconnect refused: status %q (owner %d apt %d)", rec.Status, ownerID, apartmentID)
	}
	rec.Status = "verifying"
	rec.LastError = ""
	rec.ReconnectGen++
	rec.UpdatedAt = now.UTC().Format(time.RFC3339)
	if err := store.UpsertPropertyMap(ctx, rec); err != nil {
		return PropertyMapRecord{}, err
	}
	return rec, nil
}
