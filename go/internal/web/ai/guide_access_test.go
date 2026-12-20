package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func accessPath(w *guideCardWorld) string {
	return "/apartments/" + itoa64(w.apt) + "/access"
}

func accessPost(t *testing.T, w *guideCardWorld, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return guideTestDo(t, w.mux, http.MethodPost, accessPath(w), w.host, form)
}

func TestAccessSaveTypesAndSecrecy(t *testing.T) {
	w := newGuideCardWorld(t)
	seed := "Z7*p"
	for _, typ := range []string{"gate", "building_entrance", "garage", "bike_room", "other"} {
		form := url.Values{"action": {"save"}, "position": {"1"}, "code_type": {typ}, "code": {seed + "-" + typ}}
		if typ == "other" {
			form.Set("custom_label", "Roof")
		}
		rec := accessPost(t, w, form)
		if rec.Code != 303 {
			t.Fatalf("%s save: %d", typ, rec.Code)
		}
	}
	var enc string
	if err := w.pool.QueryRow(context.Background(), `SELECT code_enc FROM apartment_entry_code WHERE apartment_id=$1 AND position=1`, w.apt).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if enc == seed+"-gate" || strings.Contains(enc, seed) {
		t.Fatal("ciphertext equals plaintext")
	}
	page := guideTestDo(t, w.mux, http.MethodGet, accessPath(w), w.host, nil).Body.String()
	for _, typ := range []string{"gate", "building_entrance", "garage", "bike_room", "other"} {
		if strings.Contains(page, seed+"-"+typ) {
			t.Fatal("response leaks code")
		}
	}
}

func TestAccessValidation(t *testing.T) {
	w := newGuideCardWorld(t)
	bad := []url.Values{
		{"action": {"save"}, "code_type": {"other"}, "code": {"abc"}},
		{"action": {"save"}, "code_type": {"other"}, "custom_label": {strings.Repeat("x", 61)}, "code": {"abc"}},
		{"action": {"save"}, "code_type": {"gate"}, "code": {"has space"}},
		{"action": {"save"}, "code_type": {"gate"}, "code": {"ok1"}, "valid_until": {"2020-01-01"}},
	}
	for _, form := range bad {
		rec := accessPost(t, w, form)
		if rec.Code != 303 {
			t.Fatalf("expected redirect, got %d", rec.Code)
		}
		if strings.Contains(location(rec), "GATE") || strings.Contains(location(rec), form.Get("code")) {
			t.Fatal("code in redirect URL")
		}
	}
	var n int64
	_ = w.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM apartment_entry_code WHERE apartment_id=$1`, w.apt).Scan(&n)
	if n != 0 {
		t.Fatal("validation wrote rows")
	}
}

func TestAccessFourthRowForeignCSRF(t *testing.T) {
	w := newGuideCardWorld(t)
	for i := 0; i < 3; i++ {
		accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"C" + itoa64(int64(i))}})
	}
	if rec := accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"C4"}}); location(rec) == "" {
		t.Fatal("expected redirect")
	}
	if rec := guideTestDo(t, w.mux, http.MethodGet, accessPath(w), w.stranger, nil); rec.Code != 404 {
		t.Fatalf("foreign apt: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, accessPath(w), strings.NewReader("action=save&code_type=gate&code=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "en"})
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusSeeOther && strings.Contains(rec.Header().Get("Location"), "access") {
		t.Fatal("POST without CSRF should not succeed")
	}
}

func TestAccessReplaceClearRenumber(t *testing.T) {
	w := newGuideCardWorld(t)
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"A1"}})
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"garage"}, "code": {"B2"}})
	accessPost(t, w, url.Values{"action": {"save"}, "position": {"1"}, "code_type": {"gate"}, "code": {"A9"}})
	accessPost(t, w, url.Values{"action": {"clear"}, "position": {"1"}})
	got := accessPositions(t, w)
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("renumber got %v", got)
	}
}

func TestAccessClearMiddleOfThreeRenumber(t *testing.T) {
	w := newGuideCardWorld(t)
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"A1"}})
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"building_entrance"}, "code": {"B2"}})
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"garage"}, "code": {"C3"}})
	rec := accessPost(t, w, url.Values{"action": {"clear"}, "position": {"2"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("clear middle of three: %d", rec.Code)
	}
	got := accessPositions(t, w)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("after clearing position 2 got %v, want [1 2]", got)
	}
}

func TestAccessClearThreeCodesRenumber(t *testing.T) {
	w := newGuideCardWorld(t)
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"A1"}})
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"building_entrance"}, "code": {"B2"}})
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"garage"}, "code": {"C3"}})
	rec := accessPost(t, w, url.Values{"action": {"clear"}, "position": {"1"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("clear first of three: %d", rec.Code)
	}
	got := accessPositions(t, w)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("after clearing position 1 got %v, want [1 2]", got)
	}
	rec = accessPost(t, w, url.Values{"action": {"clear"}, "position": {"1"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("clear first of two: %d", rec.Code)
	}
	got = accessPositions(t, w)
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("after second clear got %v, want [1]", got)
	}
}

func accessPositions(t *testing.T, w *guideCardWorld) []int {
	t.Helper()
	rows, err := w.pool.Query(context.Background(), `SELECT position FROM apartment_entry_code WHERE apartment_id=$1 ORDER BY position`, w.apt)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var pos []int
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		pos = append(pos, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return pos
}

func TestAccessInlineValidationPreservesEntryAddOnReturnTo(t *testing.T) {
	w := newGuideCardWorld(t)
	returnTo := "/apartments/" + itoa64(w.apt) + "?view=settings&section=lock#sec-lock"
	form := url.Values{
		"action":    {"save"},
		"code_type": {"gate"},
		"code":      {"bad space"},
		"return_to": {returnTo},
	}
	rec := accessPost(t, w, form)
	if rec.Code != 303 {
		t.Fatalf("expected redirect, got %d", rec.Code)
	}
	loc := location(rec)
	if !strings.Contains(loc, "entry_add=1") {
		t.Fatalf("inline validation must keep add form open: %q", loc)
	}
	if !strings.Contains(loc, "section=lock") {
		t.Fatalf("must return to property lock section: %q", loc)
	}
}

func TestAccessInlineValidationPreservesEntryEditOnReturnTo(t *testing.T) {
	w := newGuideCardWorld(t)
	accessPost(t, w, url.Values{"action": {"save"}, "code_type": {"gate"}, "code": {"OK1"}})
	returnTo := "/apartments/" + itoa64(w.apt) + "?view=settings&section=lock#sec-lock"
	form := url.Values{
		"action":    {"save"},
		"position":  {"1"},
		"code_type": {"gate"},
		"code":      {"bad space"},
		"return_to": {returnTo},
	}
	rec := accessPost(t, w, form)
	loc := location(rec)
	if !strings.Contains(loc, "entry_edit=1") {
		t.Fatalf("inline edit validation must keep edit form open: %q", loc)
	}
}

func TestAccessHasActiveLock(t *testing.T) {
	cases := []struct {
		name         string
		lockProvider string
		lockID       string
		want         bool
	}{
		{name: "disabled empty provider with retained lock_id", lockProvider: "", lockID: "lock-1", want: false},
		{name: "disabled whitespace provider with retained lock_id", lockProvider: "   ", lockID: "lock-1", want: false},
		{name: "unknown provider with lock_id", lockProvider: "other", lockID: "lock-1", want: false},
		{name: "ttlock without lock_id", lockProvider: "ttlock", lockID: "", want: false},
		{name: "ttlock with whitespace lock_id", lockProvider: "ttlock", lockID: "   ", want: false},
		{name: "ttlock with lock_id", lockProvider: "ttlock", lockID: "lock-1", want: true},
		{name: "ttlock with surrounding whitespace", lockProvider: " ttlock ", lockID: " lock-1 ", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accessHasActiveLock(tc.lockProvider, tc.lockID); got != tc.want {
				t.Fatalf("accessHasActiveLock(%q, %q) = %v, want %v", tc.lockProvider, tc.lockID, got, tc.want)
			}
		})
	}
}

func TestAccessLockPreview(t *testing.T) {
	w := newGuideCardWorld(t)
	guideTestExec(t, w.pool, `UPDATE apartment SET lock_provider=NULL, lock_id='lock-1' WHERE id=$1`, w.apt)
	disabledBody := guideTestDo(t, w.mux, http.MethodGet, accessPath(w), w.host, nil).Body.String()
	if strings.Contains(disabledBody, "Apartment door code") || strings.Contains(disabledBody, "Sent by the smart lock") {
		t.Fatal("disabled door codes with retained lock_id should not render smart-lock preview card")
	}

	guideTestExec(t, w.pool, `UPDATE apartment SET lock_provider='ttlock', lock_id='lock-1' WHERE id=$1`, w.apt)
	body := guideTestDo(t, w.mux, http.MethodGet, accessPath(w), w.host, nil).Body.String()
	if !strings.Contains(body, "Apartment door code") && !strings.Contains(body, "Sent by the smart lock") {
		t.Fatal("missing lock card")
	}
}

func TestAccessRevealRequiresOwnerAndCSRF(t *testing.T) {
	w := newGuideCardWorld(t)
	if rec := accessPost(t, w, url.Values{"action": {"save"}, "position": {"1"}, "code_type": {"gate"}, "code": {"98765"}}); rec.Code != 303 {
		t.Fatalf("save: %d", rec.Code)
	}
	page := guideTestDo(t, w.mux, http.MethodGet, accessPath(w), w.host, nil).Body.String()
	if strings.Contains(page, "98765") || !strings.Contains(page, "••••5") {
		t.Fatal("page must stay masked")
	}
	rec := accessPost(t, w, url.Values{"action": {"reveal"}, "position": {"1"}})
	if rec.Code != 200 {
		t.Fatalf("owner reveal: %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("reveal must be no-store")
	}
	var got map[string]string
	if err := jsonUnmarshal(rec.Body.Bytes(), &got); err != nil || got["code"] != "98765" {
		t.Fatalf("reveal body: %q %v", rec.Body.String(), err)
	}
	if rec := accessPost(t, w, url.Values{"action": {"reveal"}, "position": {"2"}}); rec.Code != 404 {
		t.Fatalf("empty slot: %d", rec.Code)
	}
	if rec := guideTestDo(t, w.mux, http.MethodPost, accessPath(w), w.stranger, url.Values{"action": {"reveal"}, "position": {"1"}}); rec.Code != 404 {
		t.Fatalf("stranger reveal: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, accessPath(w), strings.NewReader("action=reveal&position=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "ubyhost_lang", Value: "en"})
	noCSRF := httptest.NewRecorder()
	w.mux.ServeHTTP(noCSRF, req)
	if noCSRF.Code == 200 {
		t.Fatal("POST without CSRF must not reveal")
	}
}
