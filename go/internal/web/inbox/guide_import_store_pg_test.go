package inbox

import (
	"context"
	"testing"
)

func TestGuideImportStoreReadsOnlyOwnApartmentsPG(t *testing.T) {
	pool := inboxTestPool(t)
	ctx := context.Background()

	var ownerID, otherID, aptID, otherAptID, parkingID, checkinID int64
	for _, u := range []struct {
		name string
		id   *int64
	}{{"guide-import-owner@example.com", &ownerID}, {"guide-import-other@example.com", &otherID}} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO user_account (username, password_hash, role, active, created_at)
			 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, u.name,
		).Scan(u.id); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []struct {
		owner int64
		name  string
		id    *int64
	}{{ownerID, "Loft Vinohrady", &aptID}, {otherID, "Cizí byt", &otherAptID}} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
			 VALUES ($1, $2, 1, $3, '111111', '2026-01-01T00:00:00Z') RETURNING id`, a.owner, a.name, "tok-"+a.name,
		).Scan(a.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO guide_item (apartment_id, topic, kind, title, steps, state, source, sort_order, created_at, updated_at)
		 VALUES ($1, 'arrival', 'parking', '', 'Modrá zóna před domem.', 'check', 'booking', 4, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
		 RETURNING id`, aptID,
	).Scan(&parkingID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO guide_item (apartment_id, topic, kind, title, steps, state, source, sort_order, created_at, updated_at)
		 VALUES ($1, 'arrival', 'checkin', '', 'Od 15:00.', 'done', 'host', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
		 RETURNING id`, aptID,
	).Scan(&checkinID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO guide_item (apartment_id, topic, kind, title, steps, state, source, sort_order, created_at, updated_at)
		 VALUES ($1, 'arrival', 'parking', '', 'Cizí parkování.', 'check', 'booking', 4, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, otherAptID,
	); err != nil {
		t.Fatal(err)
	}

	st := &PGStore{Pool: pool}

	apts, err := st.ListGuideApartments(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(apts) != 1 || apts[0].ID != aptID || apts[0].Name != "Loft Vinohrady" {
		t.Fatalf("apartments of owner = %+v", apts)
	}

	items, err := st.ListApartmentGuideItems(ctx, ownerID, aptID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != checkinID || items[1].ID != parkingID {
		t.Fatalf("items = %+v, want the check-in and parking cards in sort order", items)
	}
	if foreign, err := st.ListApartmentGuideItems(ctx, ownerID, otherAptID); err != nil || len(foreign) != 0 {
		t.Fatalf("owner must not read another owner's apartment: %+v, %v", foreign, err)
	}

	it, found, err := st.GetApartmentGuideItem(ctx, ownerID, parkingID)
	if err != nil || !found {
		t.Fatalf("get own item: found %v, err %v", found, err)
	}
	if it.Kind != "parking" || it.ApartmentID != aptID || it.Steps != "Modrá zóna před domem." || it.State != "check" {
		t.Errorf("item = %+v", it)
	}
	if _, found, _ := st.GetApartmentGuideItem(ctx, otherID, parkingID); found {
		t.Error("another owner must not see this item")
	}

	if _, err := st.UpsertWorkspaceGuideCard(ctx, ownerID, WorkspaceGuideCard{
		Topic: "arrival", Title: "Parkování", Steps: it.Steps, Visibility: "booked",
	}, "2026-01-02T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	cards, err := st.ListWorkspaceGuideCards(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].Title != "Parkování" || cards[0].Steps != "Modrá zóna před domem." {
		t.Fatalf("workspace cards after promote = %+v", cards)
	}
}
