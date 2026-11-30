package stays

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

func TestGuestFormAdminTemplateFiledGuestRendersWithoutError(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		guest guestFormValues
		want  string
	}{
		{
			name: "filed_by_hand",
			guest: guestFormValues{
				ID:          7,
				SubmitState: "sent",
				Surname:     "Novak",
				FirstName:   "Anna",
				ManualFiled: "29.11.2026 18:00",
			},
			want: "29.11.2026 18:00",
		},
		{
			name: "submitted_via_ubyport",
			guest: guestFormValues{
				ID:          8,
				SubmitState: "sent",
				Surname:     "Weber",
				FirstName:   "Max",
				SubmittedAt: "29.11.2026 19:00",
			},
			want: "29.11.2026 19:00",
		},
	}
	getenv := func(k string) string {
		if k == "SECRET_KEY" {
			return "test-secret-key-for-guest-form-filed"
		}
		return ""
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := tc.guest
			data := guestFormData{
				Reservation: guestFormRes{ID: 42},
				Guest:       &g,
				Lang:        "en",
				Editing:     true,
				Filed:       true,
				CSRF:        "tok",
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/guests/7", nil)
			page := layout.Page{Title: "Guest", Nav: "reservations", BodyKind: "form", V2: true}
			if err := layout.RenderPinnedCSRF(rec, req, layout.Env{Getenv: getenv, Now: now}, nil, page, pages, "guest_form_admin", data); err != nil {
				t.Fatalf("RenderPinnedCSRF(guest_form_admin): %v", err)
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("rendered form missing %q", tc.want)
			}
		})
	}
}
