package properties

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func bufferTestGet(mux http.Handler, path string, user int64, lang string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept", "text/html")
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: lang})
	req.AddCookie(&http.Cookie{
		Name:  session.CookieName,
		Value: session.Sign(apartmentCreateSecret, map[string]any{"uid": user, "sv": 1}, testNow),
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func dcHoursPtr(v int64) *int64 { return &v }

func TestDoorCodeEarlyLateHoursRenderSaveAndRefusal(t *testing.T) {
	g := loadApartmentUpdateGolden(t)
	pool := testPool(t)
	apartmentCreateSeed(t, pool, apartmentCreateGolden{Seed: g.Seed})

	mux := http.NewServeMux()
	RegisterApartmentDetail(mux, noWrap, pool, apartmentUpdateGetenv, testClock)
	RegisterApartmentUpdate(mux, noWrap, pool, apartmentUpdateGetenv, testClock)

	post := func(extra map[string]string) *httptest.ResponseRecorder {
		fields := map[string]string{
			"internal_name":     "Loft",
			"legal_entity_id":   "21",
			"checkin_hour":      "12",
			"checkout_hour":     "11",
			"door_code_section": "1",
		}
		for k, v := range extra {
			fields[k] = v
		}
		return apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, fields)
	}
	savedHours := func() (int64, int64) {
		var early, late int64
		if err := pool.QueryRow(context.Background(),
			`SELECT COALESCE(door_code_early_hours, -1), COALESCE(door_code_late_hours, -1) FROM apartment WHERE id = 201`,
		).Scan(&early, &late); err != nil {
			t.Fatal(err)
		}
		return early, late
	}

	// Apartment 201 has checkin=15, checkout=10, TTLock account + locks, and default early=1 / late=1.
	rec := bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET default status = %d, want 200 (loc=%q)", rec.Code, rec.Header().Get("Location"))
	}
	adCheck(t, "default 1h early and 1h late selects", rec.Body.String(), []string{
		`<select form="property-settings-form" id="door_code_early_hours" name="door_code_early_hours">`,
		`<select form="property-settings-form" id="door_code_late_hours" name="door_code_late_hours">`,
		`<option value="1" selected>1 hour</option>`,
		`<option value="6">6 hours</option>`,
		`<option value="0">0 hours</option>`,
		`data-door-code-window data-buffer="1" data-early="1" data-late="1"`,
		`Door codes allow entry 1 hour before check-in and 1 hour after check-out.`,
		`<dd data-window-start>14:00 · arrival day</dd>`,
		`<dd data-window-end>11:00 · departure day</dd>`,
	}, []string{
		`name="door_code_buffer_hours"`,
	})

	// Asymmetric save: 3 h early, 0 h late, with 12:00 check-in / 11:00 check-out (overlap with early=3).
	rec = post(map[string]string{"door_code_early_hours": "3", "door_code_late_hours": "0"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST early=3 late=0 status = %d, want 303", rec.Code)
	}
	if early, late := savedHours(); early != 3 || late != 0 {
		t.Fatalf("saved early/late = %d/%d, want 3/0", early, late)
	}
	rec = bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	adCheck(t, "early 3h late 0h", rec.Body.String(), []string{
		`<option value="3" selected>3 hours</option>`,
		`<option value="0" selected>0 hours</option>`,
		`data-door-code-window data-buffer="3" data-early="3" data-late="0"`,
		`Door codes allow entry 3 hours before check-in until exact check-out time.`,
		`<dd data-window-start>09:00 · arrival day</dd>`,
		`<dd data-window-end>11:00 · departure day</dd>`,
		`the leaving guest&#39;s code still works when the next guest arrives`,
	}, nil)

	// Exact times: 0 h early and 0 h late, no overlap warning.
	rec = post(map[string]string{"door_code_early_hours": "0", "door_code_late_hours": "0"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST 0/0 status = %d, want 303", rec.Code)
	}
	if early, late := savedHours(); early != 0 || late != 0 {
		t.Fatalf("saved early/late = %d/%d, want 0/0", early, late)
	}
	rec = bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	adCheck(t, "exact 0h/0h", rec.Body.String(), []string{
		`<option value="0" selected>0 hours</option>`,
		`data-door-code-window data-buffer="0" data-early="0" data-late="0"`,
		`Door codes work from exact check-in time until exact check-out time.`,
		`<dd data-window-start>12:00 · arrival day</dd>`,
		`<dd data-window-end>11:00 · departure day</dd>`,
	}, []string{
		`the leaving guest&#39;s code still works when the next guest arrives`,
	})

	// Out-of-range values are ignored per field: early stays 2 when posted as 7 or -1; late saves when valid.
	rec = post(map[string]string{"door_code_early_hours": "2", "door_code_late_hours": "2"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST 2/2 status = %d, want 303", rec.Code)
	}
	rec = post(map[string]string{"door_code_early_hours": "7", "door_code_late_hours": "5"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST early=7 status = %d, want 303", rec.Code)
	}
	if early, late := savedHours(); early != 2 || late != 5 {
		t.Fatalf("after early=7 saved early/late = %d/%d, want 2/5", early, late)
	}
	rec = post(map[string]string{"door_code_early_hours": "-1", "door_code_late_hours": "5"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST early=-1 status = %d, want 303", rec.Code)
	}
	if early, late := savedHours(); early != 2 || late != 5 {
		t.Fatalf("after early=-1 saved early/late = %d/%d, want 2/5", early, late)
	}

	// Refused save re-renders the posted early/late choices in the lock sub-page while the DB keeps 2/5.
	rec = apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, map[string]string{
		"settings_section":      "lock",
		"lock_checkin_hour":     "",
		"lock_checkout_hour":    "11",
		"door_code_section":     "1",
		"door_code_early_hours": "4",
		"door_code_late_hours":  "2",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("refused save status = %d, want 400", rec.Code)
	}
	adCheck(t, "refused save keeps posted 4h early and 2h late", rec.Body.String(), []string{
		`<option value="4" selected>4 hours</option>`,
		`<option value="2" selected>2 hours</option>`,
		`data-door-code-window data-buffer="4" data-early="4" data-late="2"`,
	}, nil)
}

func TestDetailHoursOverlapAsymmetric(t *testing.T) {
	cases := []struct {
		name        string
		in, out     int64
		early, late int
		want        bool
	}{
		{"exact times never overlap", 12, 11, 0, 0, false},
		{"early hours overlap a 1h gap", 12, 11, 3, 0, true},
		{"late hours overlap a 1h gap", 12, 11, 0, 2, true},
		{"wide gap fits asymmetric hours", 15, 10, 3, 1, false},
		{"gap equal to early plus late does not overlap", 15, 10, 3, 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detailHoursOverlap(dcHoursPtr(tc.in), dcHoursPtr(tc.out), tc.early, tc.late); got != tc.want {
				t.Fatalf("detailHoursOverlap(%d, %d, %d, %d) = %v, want %v", tc.in, tc.out, tc.early, tc.late, got, tc.want)
			}
		})
	}
}

func TestDetailWindowAsymmetricMidnightWrap(t *testing.T) {
	cases := []struct {
		name               string
		checkin, checkout  int64
		early, late        int
		startHour, endHour int
		startPrev, endNext bool
	}{
		{"early only", 15, 10, 3, 0, 12, 10, false, false},
		{"late only", 15, 10, 0, 3, 15, 13, false, false},
		{"early wraps to previous day", 3, 20, 6, 0, 21, 20, true, false},
		{"late wraps to next day", 15, 22, 0, 6, 15, 4, false, true},
		{"both wrap", 3, 20, 6, 6, 21, 2, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, out := tc.checkin, tc.checkout
			v := &detailView{
				A:    &detailApt{CheckinHour: &in, CheckoutHour: &out},
				Door: &detailDoor{EarlyHours: tc.early, LateHours: tc.late},
			}
			w := v.Window()
			if !w.Complete || w.StartHour != tc.startHour || w.EndHour != tc.endHour || w.StartPrevious != tc.startPrev || w.EndNext != tc.endNext {
				t.Fatalf("Window() = %+v, want start %02d previous=%v, end %02d next=%v", w, tc.startHour, tc.startPrev, tc.endHour, tc.endNext)
			}
		})
	}
}
