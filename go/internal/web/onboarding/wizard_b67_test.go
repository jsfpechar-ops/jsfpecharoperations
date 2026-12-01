package onboarding

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

func TestWizardB6StepOrder(t *testing.T) {
	want := []string{"property", "guest_link", "calendar", "police"}
	if !reflect.DeepEqual(Steps, want) {
		t.Fatalf("Steps = %v, want %v", Steps, want)
	}
	if got := NextStep("property"); got != "guest_link" {
		t.Errorf("NextStep(property) = %q, want guest_link", got)
	}
	if got := NextStep("guest_link"); got != "calendar" {
		t.Errorf("NextStep(guest_link) = %q, want calendar", got)
	}
	if got := NextStep("calendar"); got != "police" {
		t.Errorf("NextStep(calendar) = %q, want police", got)
	}
	if got := NextStep("police"); got != "done" {
		t.Errorf("NextStep(police) = %q, want done", got)
	}
	if got := PrevStep("calendar"); got != "guest_link" {
		t.Errorf("PrevStep(calendar) = %q, want guest_link", got)
	}
}

func TestWizardB67Helpers(t *testing.T) {
	id := int64(5)
	v := &wizardView{
		Lang:          "cs",
		Permalink:     "https://ubyhost.cz/l/vinohrady-abc123",
		Pin:           "482910",
		OperatorFirst: "Jan",
		OperatorICO:   "27074358",
		OperatorSeat:  "Korunní 12, 120 00 Praha 2",
		Entities:      []wizardEntity{{ID: 5, Name: "Ubytování Novák s.r.o."}},
		Apt: &wizardApt{
			ID:            42,
			LegalEntityID: &id,
			InternalName:  "Apartmán Vinohrady",
			AddrStreet:    "Korunní",
			AddrHouseNo:   "12",
			AddrOrientNo:  "3",
			AddrObec:      "Praha 2",
			AddrZip:       "12000",
		},
	}

	if got := v.OperatorName(); got != "Ubytování Novák s.r.o." {
		t.Errorf("OperatorName = %q", got)
	}

	for _, lang := range []string{"cs", "en", "vi"} {
		v.Lang = lang
		for _, platform := range []string{"airbnb", "booking", "whatsapp"} {
			msg := v.GuestMessage(platform)
			if !strings.Contains(msg, v.Permalink) || !strings.Contains(msg, v.Pin) || !strings.Contains(msg, "Apartmán Vinohrady") {
				t.Errorf("GuestMessage(%s, %s) missing fields: %q", lang, platform, msg)
			}
			if strings.Contains(msg, "—") {
				t.Errorf("GuestMessage(%s, %s) contains em dash: %q", lang, platform, msg)
			}
		}
		req := v.PoliceRequestText()
		for _, want := range []string{"Ubytování Novák s.r.o.", "27074358", "Korunní 12/3, 12000 Praha 2", "Apartmán Vinohrady"} {
			if !strings.Contains(req, want) {
				t.Errorf("PoliceRequestText(%s) missing %q: %q", lang, want, req)
			}
		}
		if strings.Contains(req, "—") {
			t.Errorf("PoliceRequestText(%s) contains em dash", lang)
		}
	}

	v.PoliceErrors = []FieldError{{Field: "uby_idub", Message: "bad"}}
	if v.HasFacilityError() {
		t.Error("HasFacilityError should be false for uby_idub only")
	}
	v.PoliceErrors = append(v.PoliceErrors, FieldError{Field: "uby_name", Message: "bad"})
	if !v.HasFacilityError() {
		t.Error("HasFacilityError should be true for uby_name")
	}
}

func TestWelcomeAndWizardI18nParityAndNoEmDash(t *testing.T) {
	for _, cat := range []struct {
		name string
		raw  []byte
	}{
		{"welcometemplates/i18n.json", welcomeTextJSON},
		{"wizardtext/b67_i18n.json", wizardB67TextJSON},
	} {
		var parsed map[string]map[string]string
		if err := json.Unmarshal(cat.raw, &parsed); err != nil {
			t.Fatalf("%s: invalid json: %v", cat.name, err)
		}
		cs := parsed["cs"]
		for _, lang := range []string{"cs", "en", "vi"} {
			m := parsed[lang]
			if len(m) == 0 {
				t.Fatalf("%s: missing language %s", cat.name, lang)
			}
			for k := range cs {
				val, ok := m[k]
				if !ok || strings.TrimSpace(val) == "" {
					t.Errorf("%s: lang %s missing key %q", cat.name, lang, k)
				}
				if strings.Contains(val, "—") {
					t.Errorf("%s: lang %s key %q contains forbidden em dash", cat.name, lang, k)
				}
			}
		}
	}
}

func TestOnboardingTemplatesNoInlineStyles(t *testing.T) {
	checkFS := func(name string, fsys fs.FS, pattern string) {
		t.Helper()
		matches, err := fs.Glob(fsys, pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range matches {
			raw, err := fs.ReadFile(fsys, p)
			if err != nil {
				t.Fatal(err)
			}
			s := string(raw)
			if strings.Contains(s, "<style") || strings.Contains(s, `style="`) {
				t.Errorf("%s (%s): forbidden inline <style> or style= attribute", p, name)
			}
		}
	}
	checkFS("welcome", welcomeFiles, "welcometemplates/*.tmpl")
	checkFS("wizard", wizardFiles, "wizardtemplates/*.tmpl")
	checkFS("onboardingpage", onboardingPageFiles, "onboardingpage/*.tmpl")
}

func TestWizardB67TemplatesContainRequiredFeatures(t *testing.T) {
	mustContain := func(path string, fsys fs.FS, needles ...string) {
		t.Helper()
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		for _, n := range needles {
			if !strings.Contains(s, n) {
				t.Errorf("%s missing %q", path, n)
			}
		}
	}

	mustContain("welcometemplates/welcome.tmpl", welcomeFiles,
		`/static/onboarding-wizard.css`, `/static/welcome_step1.js`,
		`href="/welcome/property"`, `data-welcome-tour-dialog`, `data-welcome-tour-fallback`,
	)
	mustContain("welcometemplates/welcome_property.tmpl", welcomeFiles,
		`data-welcome-ares-btn`, `name="fill_from_register"`, `data-welcome-ares-confirmed`,
		`data-ruian-suggest`, `data-welcome-addr-pill`, `data-welcome-operator-details`,
		`name="operator_contact_email"`, `name="checkin_hour"`, `name="checkout_hour"`,
	)
	mustContain("wizardtemplates/guest_link.tmpl", wizardFiles,
		`wiz-phone-preview`, `data-rehearsal-inline`, `value="demo"`,
		`data-wiz-tab="airbnb"`, `data-wiz-tab="booking"`, `data-wiz-tab="whatsapp"`,
		`rows="5"`, `wiz-where-tip`,
	)
	mustContain("wizardtemplates/calendar.tmpl", wizardFiles,
		`wiz-cal-picker`, `value="airbnb"`, `value="booking"`, `value="other"`, `value="later"`,
		`data-cal-guide="airbnb"`, `data-cal-guide="booking"`, `data-cal-url-guard`, `data-cal-connected`,
	)
	mustContain("wizardtemplates/police.tmpl", wizardFiles,
		`data-police-triage="have"`, `data-police-triage="wait"`,
		`wiz-police-letter-open`, `{{template "wizard_letter_figure" .}}`,
		`wiz-police-facility-details`, `wiz-police-auto-details`,
		`id="police-request-text"`, `data-copy="police-request-text"`,
	)
	mustContain("wizardtemplates/done.tmpl", wizardFiles,
		`wiz-done-celebrate`, `data-setup-celebrate="done"`,
		`data-ready-card`, `/apartments/{{.Apt.ID}}/qr-card.pdf`, `data-turbo="false"`,
		`href="/"`,
	)
}
