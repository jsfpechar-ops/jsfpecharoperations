package pmscal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var tlSeq atomic.Int64

func tlPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_pmscal_%d", time.Now().UnixNano())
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
	files, _ := filepath.Glob("../../../../migrations_pg/*.sql")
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

func tlOwner(t *testing.T, pool *pgxpool.Pool, username string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO user_account (username, password_hash, role, active, created_at)
		 VALUES ($1, 'h', 'host', 1, '2026-01-01T00:00:00Z') RETURNING id`, username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func tlApartment(t *testing.T, pool *pgxpool.Pool, owner int64, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO apartment (owner_user_id, internal_name, active, permalink_token, permalink_pin, created_at)
		 VALUES ($1, $2, 1, $3, '1234', '2026-01-01T00:00:00Z') RETURNING id`,
		owner, name, fmt.Sprintf("tl-tok-%d", tlSeq.Add(1))).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func tlReservation(t *testing.T, pool *pgxpool.Pool, apt int64, from, to, source, status string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO reservation (apartment_id, uid, date_from, date_to, source, status,
		created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z') RETURNING id`,
		apt, fmt.Sprintf("tl-res-%d", tlSeq.Add(1)), from, to, source, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func tlGuest(t *testing.T, pool *pgxpool.Pool, reservationID int64, submitState string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO guest (reservation_id, submit_state, created_at, updated_at)
		VALUES ($1, $2, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, reservationID, submitState); err != nil {
		t.Fatal(err)
	}
}

func TestComplianceOf(t *testing.T) {
	cases := map[string]string{
		"":                       "attention",
		"accepted":               "done",
		"accepted,not_required":  "done",
		"accepted,sent":          "done",
		"sent":                   "done",
		"pending":                "attention",
		"sending,ready":          "attention",
		"accepted,failed":        "action",
		"accepted,unknown_state": "action",
	}
	for in, want := range cases {
		if got := complianceOf(in); got != want {
			t.Errorf("complianceOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChannelBadge(t *testing.T) {
	cases := map[string]string{
		"booking": "BDC", "Booking.com": "BDC", "airbnb": "ABB", "ABB": "ABB",
		"ical": "Direct", "": "Direct",
	}
	for in, want := range cases {
		if got := channelBadge(in); got != want {
			t.Errorf("channelBadge(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildTimelineClipsBarsToWindow(t *testing.T) {
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	apts := []Apartment{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}
	bars := []TimelineBar{
		{ReservationID: 1, ApartmentID: 1, DateFrom: "2026-12-08", DateTo: "2026-12-12"},
		{ReservationID: 2, ApartmentID: 1, DateFrom: "2026-12-20", DateTo: "2026-12-23"},
		{ReservationID: 3, ApartmentID: 2, DateFrom: "2026-12-23", DateTo: "2026-12-30"},
		{ReservationID: 4, ApartmentID: 9, DateFrom: "2026-12-11", DateTo: "2026-12-12"},
		{ReservationID: 5, ApartmentID: 2, DateFrom: "2026-12-01", DateTo: "2026-12-05"},
	}
	rows := BuildTimeline(apts, bars, from, 14)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	a := rows[0].Segments
	if len(a) != 2 || a[0].StartCol != 0 || a[0].Span != 2 || a[1].StartCol != 10 || a[1].Span != 3 {
		t.Fatalf("apartment A segments = %+v", a)
	}
	b := rows[1].Segments
	if len(b) != 1 || b[0].ReservationID != 3 || b[0].StartCol != 13 || b[0].Span != 1 {
		t.Fatalf("apartment B segments = %+v", b)
	}
}

func TestLoadTimelineBarsPG(t *testing.T) {
	pool := tlPool(t)
	ctx := context.Background()
	ownerA := tlOwner(t, pool, "tl-owner-a")
	ownerB := tlOwner(t, pool, "tl-owner-b")
	a1 := tlApartment(t, pool, ownerA, "A1")
	a2 := tlApartment(t, pool, ownerA, "A2")
	b1 := tlApartment(t, pool, ownerB, "B1")

	r1 := tlReservation(t, pool, a1, "2026-12-10", "2026-12-12", "booking", "active")
	tlGuest(t, pool, r1, "accepted")
	r2 := tlReservation(t, pool, a2, "2026-12-15", "2026-12-18", "airbnb", "active")
	tlGuest(t, pool, r2, "sent")
	tlGuest(t, pool, r2, "pending")
	r3 := tlReservation(t, pool, a1, "2026-12-20", "2026-12-22", "ical", "active")
	tlGuest(t, pool, r3, "failed")
	tlReservation(t, pool, a1, "2026-11-01", "2026-11-03", "ical", "active")
	tlReservation(t, pool, a2, "2026-12-11", "2026-12-13", "ical", "cancelled")
	rB := tlReservation(t, pool, b1, "2026-12-10", "2026-12-12", "booking", "active")

	store := &PGStore{Pool: pool}
	bars, err := store.LoadTimelineBars(ctx, ownerA, "2026-12-10", "2026-12-23")
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 3 {
		t.Fatalf("owner A bars = %d, want 3: %+v", len(bars), bars)
	}
	want := []struct {
		id         int64
		apt        int64
		channel    string
		compliance string
	}{
		{r1, a1, "BDC", "done"},
		{r3, a1, "Direct", "action"},
		{r2, a2, "ABB", "attention"},
	}
	for i, w := range want {
		got := bars[i]
		if got.ReservationID != w.id || got.ApartmentID != w.apt || got.Channel != w.channel || got.Compliance != w.compliance {
			t.Errorf("bar %d = %+v, want %+v", i, got, w)
		}
	}

	barsB, err := store.LoadTimelineBars(ctx, ownerB, "2026-12-10", "2026-12-23")
	if err != nil {
		t.Fatal(err)
	}
	if len(barsB) != 1 || barsB[0].ReservationID != rB {
		t.Fatalf("owner B bars = %+v, want only reservation %d", barsB, rB)
	}
}
