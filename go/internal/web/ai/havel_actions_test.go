package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
)

func TestCanUseHavelActionsGating(t *testing.T) {
	cases := []struct {
		name       string
		billingOn  bool
		flagOn     bool
		isProd     bool
		hasAccount bool
		status     string
		plan       string
		want       bool
	}{
		{"active max allowed in prod", true, false, true, true, "active", "max", true},
		{"active standard denied in prod", true, false, true, true, "active", "standard", false},
		{"active standard denied in prod even with flag", true, true, true, true, "active", "standard", false},
		{"trialing standard denied without flag", true, false, false, true, "trialing", "standard", false},
		{"flag enabled with billing off allowed", false, true, false, false, "", "", true},
		{"flag enabled in staging allowed", true, true, false, true, "active", "standard", true},
		{"flag off with billing off denied", false, false, false, false, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canUseHavelActionsEval(tc.billingOn, tc.flagOn, tc.isProd, tc.hasAccount, tc.status, tc.plan); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	// Billing off + UBYHOST_HAVEL_ACTIONS=1 works without DB.
	envOn := func(k string) string {
		if k == "UBYHOST_HAVEL_ACTIONS" {
			return "1"
		}
		return ""
	}
	if !CanUseHavelActions(context.Background(), nil, envOn, 10) {
		t.Error("expected CanUseHavelActions=true when billing off and UBYHOST_HAVEL_ACTIONS=1")
	}
	envOff := func(string) string { return "" }
	if CanUseHavelActions(context.Background(), nil, envOff, 10) {
		t.Error("expected CanUseHavelActions=false when billing off and flag off")
	}
}

func TestParseHavelActionIntent(t *testing.T) {
	props := []HavelProperty{
		{ID: 11, Name: "Vinohrady Studio"},
		{ID: 22, Name: "Karlin Loft"},
	}

	intent, ok := ParseHavelActionIntent("Vytvoř pobyt Vinohrady Studio 2026-08-10 2026-08-14 pro 3 hosty guest@example.com", props)
	if !ok || intent.Kind != "create_stay" {
		t.Fatalf("create_stay parse failed: ok=%v intent=%+v", ok, intent)
	}
	if intent.StayInput.ApartmentID != 11 || intent.StayInput.DateFrom != "2026-08-10" || intent.StayInput.DateTo != "2026-08-14" || intent.StayInput.GuestCount != 3 || intent.StayInput.GuestEmail != "guest@example.com" {
		t.Fatalf("unexpected stay input: %+v", intent.StayInput)
	}

	if got, ok := ParseHavelActionIntent("Show upcoming arrivals for 14 days", props); !ok || got.Kind != "list_arrivals" || got.DaysAhead != 14 {
		t.Fatalf("list_arrivals parse failed: ok=%v got=%+v", ok, got)
	}
	if got, ok := ParseHavelActionIntent("Jaký je stav hlášení na policii?", props); !ok || got.Kind != "filing_status" {
		t.Fatalf("filing_status parse failed: ok=%v got=%+v", ok, got)
	}
	if got, ok := ParseHavelActionIntent("Poplatek z pobytu 2026-07", props); !ok || got.Kind != "stay_fee_summary" || got.Year != 2026 || got.Month != 7 {
		t.Fatalf("stay_fee_summary parse failed: ok=%v got=%+v", ok, got)
	}
	if got, ok := ParseHavelActionIntent("Pošli mi odkaz pro hosty pro Karlin Loft", props); !ok || got.Kind != "guest_link" || got.ApartmentID != 22 {
		t.Fatalf("guest_link parse failed: ok=%v got=%+v", ok, got)
	}
	if _, ok := ParseHavelActionIntent("How do I add a stay?", props); ok {
		t.Fatal("general help question must not match action intent")
	}
}

func TestBuildHavelStayConfirmCard(t *testing.T) {
	preview := actions.CreateStayData{
		ApartmentID:   11,
		ApartmentName: "Vinohrady Studio",
		DateFrom:      "2026-08-10",
		DateTo:        "2026-08-14",
		Nights:        4,
		GuestCount:    2,
		GuestEmail:    "guest@example.com",
		Overlap:       true,
	}
	card := BuildHavelStayConfirmCard(preview, 0, "cs", "/havel")
	if card.Type != "havel-action-confirm" {
		t.Errorf("card.Type = %q, want havel-action-confirm", card.Type)
	}
	if card.Action != "/havel/action/confirm" {
		t.Errorf("card.Action = %q, want /havel/action/confirm", card.Action)
	}
	if label := havelCatalog.T("cs", card.Confirm, nil); label != "Potvrdit a vytvořit pobyt" {
		t.Errorf("CS confirm label = %q, want Potvrdit a vytvořit pobyt", label)
	}
	if !card.Overlap || card.Nights != 4 || card.Guests != 2 {
		t.Errorf("unexpected card facts: %+v", card)
	}
	foundApt := false
	for _, h := range card.Hidden {
		if h[0] == "apartment_id" && h[1] == "11" {
			foundApt = true
		}
	}
	if !foundApt {
		t.Errorf("card hidden fields missing apartment_id=11: %+v", card.Hidden)
	}
}

func TestProposeHavelActionStandardUpgradeNote(t *testing.T) {
	props := []HavelProperty{{ID: 1, Name: "Flat A"}}
	actor := actions.Actor{Type: actions.ActorHavel, OwnerUserID: 99, ActorUsername: "stdhost"}
	envOff := func(string) string { return "" }

	for _, lang := range []string{"cs", "en", "vi"} {
		prop, matched, err := ProposeHavelAction(context.Background(), nil, envOff, actor, props, "Create stay 2026-09-01 2026-09-03", lang, "/havel")
		if err != nil || !matched || prop == nil {
			t.Fatalf("lang=%s: err=%v matched=%v prop=%v", lang, err, matched, prop)
		}
		if !prop.UpgradeRequired || prop.Card != nil {
			t.Fatalf("lang=%s: expected UpgradeRequired without confirm card, got %+v", lang, prop)
		}
		if len(prop.Links) == 0 || prop.Links[0].URL != "/predplatne" {
			t.Fatalf("lang=%s: expected /predplatne link, got %+v", lang, prop.Links)
		}
		if strings.Contains(prop.Text, "—") {
			t.Errorf("lang=%s: upgrade text contains em dash: %q", lang, prop.Text)
		}
	}
}

func TestProposeHavelActionValidationErrors(t *testing.T) {
	props := []HavelProperty{{ID: 1, Name: "Flat A"}}
	actor := actions.Actor{Type: actions.ActorHavel, OwnerUserID: 99, ActorUsername: "maxhost"}
	envOn := func(k string) string {
		if k == "UBYHOST_HAVEL_ACTIONS" {
			return "1"
		}
		return ""
	}
	// Reversed dates fail validation before touching DB.
	prop, matched, err := ProposeHavelAction(context.Background(), nil, envOn, actor, props, "Create stay 2026-09-05 2026-09-03", "en", "/havel")
	if err != nil || !matched || prop == nil {
		t.Fatalf("err=%v matched=%v prop=%v", err, matched, prop)
	}
	if prop.Card != nil || !strings.Contains(strings.ToLower(prop.Text), "after arrival") {
		t.Fatalf("expected validation error message without card, got %+v", prop)
	}
}

func TestHavelConfirmRouteRegistered(t *testing.T) {
	routes := HavelRoutes(HavelDeps{})
	mux := http.NewServeMux()
	for _, r := range routes {
		mux.HandleFunc(r.Pattern, r.Handler)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/havel/action/confirm", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET /havel/action/confirm = %d Allow=%q, want 405 POST", rec.Code, rec.Header().Get("Allow"))
	}
}
