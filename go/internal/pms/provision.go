package pms

import (
	"context"
	"errors"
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

// ProvisionWorkspace returns the owner's provider group and creates it once.
// The provider call runs outside any DB transaction.
func ProvisionWorkspace(ctx context.Context, store ProvisionStore, prov Provider, ownerID int64, providerName, title string, now time.Time) (WorkspaceRecord, error) {
	rec, err := store.GetWorkspace(ctx, ownerID, providerName)
	if err == nil {
		return rec, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return WorkspaceRecord{}, err
	}
	group, err := prov.CreateGroup(ctx, title)
	if err != nil {
		return WorkspaceRecord{}, err
	}
	stamp := now.UTC().Format(time.RFC3339)
	rec = WorkspaceRecord{OwnerUserID: ownerID, Provider: providerName, ExternalGroupID: group.ID, CreatedAt: stamp, UpdatedAt: stamp}
	if err := store.UpsertWorkspace(ctx, rec); err != nil {
		return WorkspaceRecord{}, err
	}
	return rec, nil
}

// ProvisionApartment maps one apartment to a provider property, room type and
// default rate plan. It creates them in dependency order, outside any DB
// transaction. The property map is written last, so a failed run leaves no
// half-mapped apartment and a retry starts again from the group lookup.
func ProvisionApartment(ctx context.Context, store ProvisionStore, prov Provider, ownerID, apartmentID int64, providerName, title, currency, timezone string, maxAdults int, now time.Time) (PropertyMapRecord, error) {
	existing, err := store.GetPropertyMap(ctx, ownerID, apartmentID, providerName)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return PropertyMapRecord{}, err
	}
	ws, err := ProvisionWorkspace(ctx, store, prov, ownerID, providerName, title, now)
	if err != nil {
		return PropertyMapRecord{}, err
	}
	prop, err := prov.CreateProperty(ctx, Property{GroupID: ws.ExternalGroupID, Title: title, Currency: currency, Timezone: timezone})
	if err != nil {
		return PropertyMapRecord{}, err
	}
	rt, err := prov.CreateRoomType(ctx, RoomType{PropertyID: prop.ID, Title: title, Count: 1, MaxAdults: maxAdults})
	if err != nil {
		return PropertyMapRecord{}, err
	}
	rp, err := prov.CreateRatePlan(ctx, RatePlan{PropertyID: prop.ID, RoomTypeID: rt.ID, Title: title, Currency: currency, Occupancy: maxAdults})
	if err != nil {
		return PropertyMapRecord{}, err
	}
	stamp := now.UTC().Format(time.RFC3339)
	if _, err := store.UpsertDefaultRatePlan(ctx, RatePlanRecord{
		OwnerUserID: ownerID, ApartmentID: apartmentID, Title: title, Currency: currency,
		ExternalRatePlanID: rp.ID, DefaultMinStay: 1, IsDefault: true, CreatedAt: stamp, UpdatedAt: stamp,
	}); err != nil {
		return PropertyMapRecord{}, err
	}
	status := "pending"
	if statemachine.Allowed("pms_property_map.status", status, "active") {
		status = "active"
	}
	rec := PropertyMapRecord{
		ApartmentID: apartmentID, OwnerUserID: ownerID, Provider: providerName,
		ExternalPropertyID: prop.ID, ExternalRoomTypeID: rt.ID, ExternalRatePlanID: rp.ID,
		Status: status, CreatedAt: stamp, UpdatedAt: stamp,
	}
	if err := store.UpsertPropertyMap(ctx, rec); err != nil {
		return PropertyMapRecord{}, err
	}
	return rec, nil
}
