package pmsweb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

var adminNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type fakeAdminSource struct{ rows []AdminHealthRow }

func (f fakeAdminSource) Rows(context.Context, time.Time) ([]AdminHealthRow, error) {
	return f.rows, nil
}

func adminLogin(role string) LoginFunc {
	return func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) {
		return &session.Host{Account: session.Account{Role: role}}, nil
	}
}

func serveAdmin(deps AdminHealthDeps) *httptest.ResponseRecorder {
	deps.Now = func() time.Time { return adminNow }
	rec := httptest.NewRecorder()
	AdminHealthHandler(deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/pms", nil))
	return rec
}

func TestAdminHealthRejectsNonAdmin(t *testing.T) {
	rendered := false
	rec := serveAdmin(AdminHealthDeps{
		Login:  adminLogin("host"),
		Source: fakeAdminSource{rows: []AdminHealthRow{{OwnerUserID: 3}}},
		Render: func(http.ResponseWriter, *http.Request, *session.Host, AdminHealthData) error {
			rendered = true
			return nil
		},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if rendered {
		t.Error("non-admin reached the render step")
	}
}

func TestAdminHealthRendersRowsForAdmin(t *testing.T) {
	want := []AdminHealthRow{{OwnerUserID: 3, MappedProperties: 2, UnmappedApartments: 1, OldestUnacked: "5 h", Healthy: true}}
	var got AdminHealthData
	rec := serveAdmin(AdminHealthDeps{
		Login:  adminLogin("admin"),
		Source: fakeAdminSource{rows: want},
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data AdminHealthData) error {
			got = data
			_, err := w.Write([]byte("ok"))
			return err
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if !reflect.DeepEqual(got.Rows, want) {
		t.Errorf("rows %+v, want %+v", got.Rows, want)
	}
}

func TestAdminHealthRowsCarryNoPII(t *testing.T) {
	typ := reflect.TypeOf(AdminHealthRow{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch f.Type.Kind() {
		case reflect.Int, reflect.Int64, reflect.Bool:
		case reflect.String:
			if f.Name != "OldestUnacked" {
				t.Errorf("field %s is free text; only OldestUnacked may be a string", f.Name)
			}
		default:
			t.Errorf("field %s has kind %s", f.Name, f.Type.Kind())
		}
	}
}

func TestAdminHealthTemplateFollowsDesignSystem(t *testing.T) {
	raw, err := adminTemplateFS.ReadFile("templates/admin_pms.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, bad := range []string{"style=", "<style", "\u2014"} {
		if strings.Contains(src, bad) {
			t.Errorf("template contains %q", bad)
		}
	}
	if regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).MatchString(src) {
		t.Error("template contains a raw hex colour")
	}
	if strings.Contains(src, `class="ui-sub"`) {
		t.Error("template has a grey subtitle under the title")
	}
}

func TestAdminHealthI18nParity(t *testing.T) {
	var cat map[string]map[string]string
	if err := json.Unmarshal(adminI18nJSON, &cat); err != nil {
		t.Fatal(err)
	}
	for key := range cat["en"] {
		if _, ok := cat["cs"][key]; !ok {
			t.Errorf("cs is missing %s", key)
		}
	}
	for key := range cat["cs"] {
		if _, ok := cat["en"][key]; !ok {
			t.Errorf("en is missing %s", key)
		}
	}
	for lang, keys := range cat {
		for key, v := range keys {
			if strings.Contains(v, "\u2014") {
				t.Errorf("%s %s contains an em dash", lang, key)
			}
		}
	}
}

func TestOldestRevisionAge(t *testing.T) {
	recent := "2026-12-08T02:00:00+00:00"
	if got, ok := oldestRevisionAge(&recent, adminNow, 0); got != "10 h" || !ok {
		t.Errorf("recent = %q, %v", got, ok)
	}
	old := "2026-12-06T12:00:00+00:00"
	if _, ok := oldestRevisionAge(&old, adminNow, 0); ok {
		t.Error("48 h old revision marked healthy")
	}
	if got, ok := oldestRevisionAge(nil, adminNow, 0); got != "-" || !ok {
		t.Errorf("none = %q, %v", got, ok)
	}
	if _, ok := oldestRevisionAge(nil, adminNow, 2); ok {
		t.Error("failed outbox rows marked healthy")
	}
}
