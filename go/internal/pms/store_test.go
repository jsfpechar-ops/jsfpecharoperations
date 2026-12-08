package pms

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
)

var testNow = time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)

type fakeStore struct {
	workspaces map[string]WorkspaceRecord
	maps       map[string]PropertyMapRecord
	rateCalls  int
}

func newFakeStore() *fakeStore {
	return &fakeStore{workspaces: map[string]WorkspaceRecord{}, maps: map[string]PropertyMapRecord{}}
}

func (f *fakeStore) GetWorkspace(_ context.Context, ownerID int64, provider string) (WorkspaceRecord, error) {
	rec, ok := f.workspaces[fmt.Sprintf("%d|%s", ownerID, provider)]
	if !ok {
		return WorkspaceRecord{}, ErrNotFound
	}
	return rec, nil
}

func (f *fakeStore) UpsertWorkspace(_ context.Context, rec WorkspaceRecord) error {
	f.workspaces[fmt.Sprintf("%d|%s", rec.OwnerUserID, rec.Provider)] = rec
	return nil
}

func (f *fakeStore) GetPropertyMap(_ context.Context, ownerID, apartmentID int64, provider string) (PropertyMapRecord, error) {
	rec, ok := f.maps[fmt.Sprintf("%d|%d|%s", ownerID, apartmentID, provider)]
	if !ok {
		return PropertyMapRecord{}, ErrNotFound
	}
	return rec, nil
}

func (f *fakeStore) UpsertPropertyMap(_ context.Context, rec PropertyMapRecord) error {
	f.maps[fmt.Sprintf("%d|%d|%s", rec.OwnerUserID, rec.ApartmentID, rec.Provider)] = rec
	return nil
}

func (f *fakeStore) UpsertDefaultRatePlan(_ context.Context, _ RatePlanRecord) (int64, error) {
	f.rateCalls++
	return int64(f.rateCalls), nil
}

// fakeProvider records every create call in order. The embedded nil Provider
// makes any call it does not override panic, which fails the test loudly.
type fakeProvider struct {
	Provider
	calls []string
}

func (p *fakeProvider) CreateGroup(_ context.Context, title string) (Group, error) {
	p.calls = append(p.calls, "CreateGroup")
	return Group{ID: fmt.Sprintf("g-%d", len(p.calls)), Title: title}, nil
}

func (p *fakeProvider) CreateProperty(_ context.Context, pr Property) (Property, error) {
	p.calls = append(p.calls, "CreateProperty")
	pr.ID = fmt.Sprintf("p-%d", len(p.calls))
	return pr, nil
}

func (p *fakeProvider) CreateRoomType(_ context.Context, rt RoomType) (RoomType, error) {
	p.calls = append(p.calls, "CreateRoomType")
	rt.ID = fmt.Sprintf("rt-%d", len(p.calls))
	return rt, nil
}

func (p *fakeProvider) CreateRatePlan(_ context.Context, rp RatePlan) (RatePlan, error) {
	p.calls = append(p.calls, "CreateRatePlan")
	rp.ID = fmt.Sprintf("rp-%d", len(p.calls))
	return rp, nil
}

func TestProvisionWorkspaceIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store, prov := newFakeStore(), &fakeProvider{}
	first, err := ProvisionWorkspace(ctx, store, prov, 1, "channex", "Host A", testNow)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ProvisionWorkspace(ctx, store, prov, 1, "channex", "Host A", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(prov.calls) != 1 {
		t.Fatalf("want 1 provider call, got %v", prov.calls)
	}
	if first != second {
		t.Fatalf("second call changed the mapping: %+v vs %+v", first, second)
	}
}

func TestProvisionApartmentOrderAndIdempotence(t *testing.T) {
	ctx := context.Background()
	store, prov := newFakeStore(), &fakeProvider{}
	rec, err := ProvisionApartment(ctx, store, prov, 1, 10, "channex", "Byt 1", "CZK", "Europe/Prague", 2, testNow)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"CreateGroup", "CreateProperty", "CreateRoomType", "CreateRatePlan"}
	if !reflect.DeepEqual(prov.calls, want) {
		t.Fatalf("call order: want %v, got %v", want, prov.calls)
	}
	if rec.Status != "active" || rec.ExternalPropertyID != "p-2" || rec.ExternalRoomTypeID != "rt-3" || rec.ExternalRatePlanID != "rp-4" {
		t.Fatalf("unexpected mapping %+v", rec)
	}
	again, err := ProvisionApartment(ctx, store, prov, 1, 10, "channex", "Byt 1", "CZK", "Europe/Prague", 2, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(prov.calls) != 4 {
		t.Fatalf("second call must not reach the provider: %v", prov.calls)
	}
	if again != rec {
		t.Fatalf("second call changed the mapping: %+v vs %+v", again, rec)
	}
}

func TestCrossTenantIsolation(t *testing.T) {
	ctx := context.Background()
	store, prov := newFakeStore(), &fakeProvider{}
	if _, err := ProvisionApartment(ctx, store, prov, 1, 10, "channex", "Byt 1", "CZK", "Europe/Prague", 2, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetWorkspace(ctx, 2, "channex"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner 2 read owner 1 workspace: %v", err)
	}
	if _, err := store.GetPropertyMap(ctx, 2, 10, "channex"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner 2 read owner 1 property map: %v", err)
	}
	before := len(prov.calls)
	if _, err := ProvisionWorkspace(ctx, store, prov, 2, "channex", "Host B", testNow); err != nil {
		t.Fatal(err)
	}
	if len(prov.calls) != before+1 {
		t.Fatalf("owner 2 must get its own group, calls %v", prov.calls)
	}
}

func TestStateMachineTransitions(t *testing.T) {
	cases := []struct {
		machine, from, to string
		want              bool
	}{
		{"pms_ari_outbox.state", "pending", "pushing", true},
		{"pms_ari_outbox.state", "pushing", "pending", true},
		{"pms_ari_outbox.state", "pushing", "synced", true},
		{"pms_ari_outbox.state", "failed", "pending", true},
		{"pms_ari_outbox.state", "synced", "pending", false},
		{"pms_property_map.status", "pending", "active", true},
		{"pms_property_map.status", "active", "error", true},
		{"pms_property_map.status", "active", "pending", false},
	}
	for _, c := range cases {
		if got := statemachine.Allowed(c.machine, c.from, c.to); got != c.want {
			t.Errorf("Allowed(%s, %s, %s) = %v, want %v", c.machine, c.from, c.to, got, c.want)
		}
	}
}

func pmsTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_pms_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../../../migrations_pg/*.sql")
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

// TestPGStoreTenantRoundTrip runs against a fresh migrated Postgres database
// and verifies cross-tenant workspace isolation.
func TestPGStoreTenantRoundTrip(t *testing.T) {
	pool := pmsTestPool(t)
	ctx := context.Background()
	var ownerA, ownerB int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('pms-a@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ('pms-b@example.com', 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`,
	).Scan(&ownerB); err != nil {
		t.Fatal(err)
	}
	stamp := testNow.Format(time.RFC3339)
	store := &PGStore{Pool: pool}
	if err := store.UpsertWorkspace(ctx, WorkspaceRecord{OwnerUserID: ownerA, Provider: "channex",
		ExternalGroupID: "pg-g-1", CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetWorkspace(ctx, ownerA, "channex")
	if err != nil || got.ExternalGroupID != "pg-g-1" {
		t.Fatalf("owner A round trip: %+v, %v", got, err)
	}
	if _, err := store.GetWorkspace(ctx, ownerB, "channex"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner B read owner A workspace: %v", err)
	}
}
