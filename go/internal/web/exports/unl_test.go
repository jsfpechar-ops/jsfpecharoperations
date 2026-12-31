package exports

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestStayUNLSignedOutRedirectsToLogin(t *testing.T) {
	w := newWorld(t)
	rec := w.do(http.MethodGet, "/reservations/1/ubyport.unl", nil, nil, false)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("signed out: %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login?next=/reservations/1/ubyport.unl" {
		t.Errorf("Location = %q", loc)
	}
}

func TestStayUNLForeignOrMissingStayIs404(t *testing.T) {
	w := newWorld(t)
	owner := &who{uid: 1}
	for _, path := range []string{"/reservations/3/ubyport.unl", "/reservations/999/ubyport.unl"} {
		if rec := w.do(http.MethodGet, path, owner, nil, false); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
}

func TestUNLStaySendable(t *testing.T) {
	cases := []struct {
		name, status, archived, assignment, source string
		want                                       bool
	}{
		{"active assigned ical", "active", "", "assigned", "ical", true},
		{"active assigned channex", "active", "", "assigned", "channex", true},
		{"cancelled", "cancelled", "", "assigned", "ical", false},
		{"confirmed leftover", "confirmed", "", "assigned", "ical", false},
		{"archived", "active", "2026-01-01T00:00:00+00:00", "assigned", "ical", false},
		{"unassigned pooled", "active", "", "unassigned", "channex", false},
		{"demo", "active", "", "assigned", "demo", false},
		{"ignored", "ignored", "", "assigned", "ical", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := unlStaySendable(tt.status, tt.archived, tt.assignment, tt.source); got != tt.want {
				t.Fatalf("unlStaySendable(%q, %q, %q, %q) = %v, want %v",
					tt.status, tt.archived, tt.assignment, tt.source, got, tt.want)
			}
		})
	}
}

func TestStayUNLOwnerGetsWindows1250File(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE reservation SET status = 'active' WHERE id = 1`)
	before := w.auditMax()
	rec := w.do(http.MethodGet, "/reservations/1/ubyport.unl", &who{uid: 1}, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner: %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=windows-1250" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="ubyport-stay-1.unl"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	text, err := charmap.Windows1250.NewDecoder().Bytes(rec.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	body := string(text)
	if !strings.HasPrefix(body, "A|2|") {
		t.Errorf("record A missing: %q", body)
	}
	if !strings.Contains(body, "\r\nU|") {
		t.Errorf("record U missing: %q", body)
	}
	if !strings.Contains(body, "MÜLLER") {
		t.Errorf("decrypted guest surname missing from UNL body")
	}
	if !strings.Contains(body, "01.01.2020") {
		t.Errorf("stored DDMMYYYY birth date must appear as DD.MM.YYYY in UNL")
	}
	if strings.Contains(body, "|01012020|") {
		t.Errorf("raw DDMMYYYY birth date must not leak into UNL")
	}
	if strings.Contains(body, "Dvořák") || strings.Contains(body, "DVOŘÁK") {
		t.Errorf("CZE guest must not be exported")
	}
	if w.count(`SELECT count(*) FROM audit WHERE action = 'unl_exported' AND owner_user_id = 1 AND id > $1`, before) != 1 {
		t.Fatal("want one unl_exported audit row")
	}
	if w.count(`SELECT count(*) FROM audit WHERE action = 'unl_exported' AND detail LIKE '%Müller%'`) != 0 {
		t.Error("audit detail must not carry guest PII")
	}
}

func TestStayUNLRefusesNonSendableStays(t *testing.T) {
	w := newWorld(t)
	owner := &who{uid: 1}
	before := w.auditMax()
	cases := []struct {
		name string
		path string
		prep func()
	}{
		{"cancelled", "/reservations/1/ubyport.unl", func() {
			w.exec(`UPDATE reservation SET status = 'cancelled' WHERE id = 1`)
		}},
		{"unassigned", "/reservations/1/ubyport.unl", func() {
			w.exec(`UPDATE reservation SET status = 'active', unit_assignment_state = 'unassigned' WHERE id = 1`)
		}},
		{"demo", "/reservations/4/ubyport.unl", func() {}},
		{"archived", "/reservations/5/ubyport.unl", func() {}},
		{"confirmed fixture", "/reservations/2/ubyport.unl", func() {}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tt.prep()
			rec := w.do(http.MethodGet, tt.path, owner, nil, false)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s: %d, want 404 (body %q)", tt.name, rec.Code, rec.Body.String())
			}
		})
	}
	if w.count(`SELECT count(*) FROM audit WHERE action = 'unl_exported' AND id > $1`, before) != 0 {
		t.Fatal("non-sendable stays must not write unl_exported")
	}
}
