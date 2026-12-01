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

func TestDoorCodeBufferChoiceRenderSaveAndRefusal(t *testing.T) {
	g := loadApartmentUpdateGolden(t)
	pool := testPool(t)
	apartmentCreateSeed(t, pool, apartmentCreateGolden{Seed: g.Seed})

	mux := http.NewServeMux()
	RegisterApartmentDetail(mux, noWrap, pool, apartmentUpdateGetenv, testClock)
	RegisterApartmentUpdate(mux, noWrap, pool, apartmentUpdateGetenv, testClock)

	// Apartment 201 has checkin=15, checkout=10, TTLock account + locks, and default buffer=1.
	rec := bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET default status = %d, want 200 (loc=%q)", rec.Code, rec.Header().Get("Location"))
	}
	adCheck(t, "default 1h buffer", rec.Body.String(), []string{
		`id="door_code_buffer_hours"`,
		`<input form="property-settings-form" type="radio" name="door_code_buffer_hours" value="1" checked>`,
		`1 hour before check-in until 1 hour after check-out (recommended)`,
		`<input form="property-settings-form" type="radio" name="door_code_buffer_hours" value="0">`,
		`Only between exact check-in and check-out times`,
		`data-door-code-window data-buffer="1"`,
		`Door codes allow entry 1 hour before check-in and 1 hour after checkout.`,
		`<dd data-window-start>14:00 · arrival day</dd>`,
		`<dd data-window-end>11:00 · departure day</dd>`,
	}, nil)

	// Save exact times (buffer=0) with 12:00 check-in / 11:00 check-out (would overlap with 1h buffer, must NOT overlap with 0h).
	rec = apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, map[string]string{
		"internal_name":          "Loft",
		"legal_entity_id":        "21",
		"checkin_hour":           "12",
		"checkout_hour":          "11",
		"door_code_section":      "1",
		"door_code_buffer_hours": "0",
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST buffer=0 status = %d, want 303", rec.Code)
	}
	var gotBuf int64
	if err := pool.QueryRow(context.Background(), `SELECT door_code_buffer_hours FROM apartment WHERE id = 201`).Scan(&gotBuf); err != nil {
		t.Fatal(err)
	}
	if gotBuf != 0 {
		t.Fatalf("saved door_code_buffer_hours = %d, want 0", gotBuf)
	}

	rec = bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET buffer=0 status = %d, want 200", rec.Code)
	}
	adCheck(t, "exact 0h buffer", rec.Body.String(), []string{
		`<input form="property-settings-form" type="radio" name="door_code_buffer_hours" value="0" checked>`,
		`data-door-code-window data-buffer="0"`,
		`Door codes work from exact check-in time until exact check-out time.`,
		`<dd data-window-start>12:00 · arrival day</dd>`,
		`<dd data-window-end>11:00 · departure day</dd>`,
	}, []string{
		`the leaving guest&#39;s code still works when the next guest arrives`,
	})

	// Invalid values are ignored; DB stays 0.
	rec = apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, map[string]string{
		"internal_name":          "Loft",
		"legal_entity_id":        "21",
		"checkin_hour":           "12",
		"checkout_hour":          "11",
		"door_code_section":      "1",
		"door_code_buffer_hours": "2",
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST invalid buffer status = %d, want 303", rec.Code)
	}
	if err := pool.QueryRow(context.Background(), `SELECT door_code_buffer_hours FROM apartment WHERE id = 201`).Scan(&gotBuf); err != nil {
		t.Fatal(err)
	}
	if gotBuf != 0 {
		t.Fatalf("after invalid post door_code_buffer_hours = %d, want 0", gotBuf)
	}

	// Refused save preserves unsaved buffer=1 choice in re-rendered form (while DB stays 0).
	rec = apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, map[string]string{
		"internal_name":          "Loft",
		"legal_entity_id":        "21",
		"checkin_hour":           "12",
		"checkout_hour":          "11",
		"automation_mode":        "scheduled",
		"submit_after_hours":     "99",
		"door_code_section":      "1",
		"door_code_buffer_hours": "1",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("refused save status = %d, want 400", rec.Code)
	}
	adCheck(t, "refused save keeps posted buffer=1", rec.Body.String(), []string{
		`<input form="property-settings-form" type="radio" name="door_code_buffer_hours" value="1" checked>`,
		`data-door-code-window data-buffer="1"`,
	}, nil)

	// Switch back to buffer=1 and verify overlap warning appears for 12:00 / 11:00.
	rec = apartmentFormPost(t, mux, "/apartments/201", g.CSRFNonce, 2, 0, "en", true, map[string]string{
		"internal_name":          "Loft",
		"legal_entity_id":        "21",
		"checkin_hour":           "12",
		"checkout_hour":          "11",
		"door_code_section":      "1",
		"door_code_buffer_hours": "1",
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST buffer=1 status = %d, want 303", rec.Code)
	}
	rec = bufferTestGet(mux, "/apartments/201?view=settings&section=lock", 2, "en")
	adCheck(t, "1h buffer overlap warning", rec.Body.String(), []string{
		`<input form="property-settings-form" type="radio" name="door_code_buffer_hours" value="1" checked>`,
		`the leaving guest&#39;s code still works when the next guest arrives`,
	}, nil)
}
