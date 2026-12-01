package onboarding

import (
	_ "embed"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

//go:embed wizardtext/b67_i18n.json
var wizardB67TextJSON []byte

func init() {
	// B6: value-first step order (property -> guest_link -> calendar -> police -> done).
	Steps = []string{"property", "guest_link", "calendar", "police"}
}

// wizardLoadCatalog merges the base wizard i18n catalog with B6/B7 additions.
func wizardLoadCatalog() hostweb.Catalog {
	base := hostweb.Load(wizardTextJSON)
	extra := hostweb.Load(wizardB67TextJSON)
	for lang, kv := range extra {
		if base[lang] == nil {
			base[lang] = map[string]string{}
		}
		for k, v := range kv {
			base[lang][k] = v
		}
	}
	return base
}

// OperatorName returns the selected operator's display name for previews and letters.
func (v *wizardView) OperatorName() string {
	if v.Apt != nil && v.Apt.LegalEntityID != nil {
		for _, e := range v.Entities {
			if e.ID == *v.Apt.LegalEntityID && strings.TrimSpace(e.Name) != "" {
				return strings.TrimSpace(e.Name)
			}
		}
	}
	if len(v.Entities) == 1 && strings.TrimSpace(v.Entities[0].Name) != "" {
		return strings.TrimSpace(v.Entities[0].Name)
	}
	return v.OperatorFirst
}

// HasFacilityError reports whether any police validation error targets the facility fields.
func (v *wizardView) HasFacilityError() bool {
	for _, e := range v.PoliceErrors {
		switch e.Field {
		case "uby_mark", "uby_name", "uby_contact":
			return true
		}
	}
	return false
}

// GuestMessage returns the crisp 4-5 line copy-ready guest message for platform.
func (v *wizardView) GuestMessage(platform string) string {
	key := "wizard.guest_link.msg_airbnb"
	switch platform {
	case "booking":
		key = "wizard.guest_link.msg_booking"
	case "whatsapp":
		key = "wizard.guest_link.msg_whatsapp"
	}
	return wizardText.T(v.Lang, key, map[string]any{
		"url":                 v.Permalink,
		"pin":                 v.Pin,
		"operator_first_name": v.OperatorFirst,
		"property_name":       v.Apt.InternalName,
	})
}

// PoliceRequestText returns the prefilled Foreign Police UBY-WS access request.
func (v *wizardView) PoliceRequestText() string {
	op := v.OperatorName()
	if op == "" {
		op = "-"
	}
	ico := v.OperatorICO
	if ico == "" {
		ico = "-"
	}
	seat := v.OperatorSeat
	if seat == "" {
		seat = "-"
	}
	addr := v.formattedAddress()
	if addr == "" {
		addr = "-"
	}
	return wizardText.T(v.Lang, "wizard.police.req_template", map[string]any{
		"operator": op,
		"ico":      ico,
		"seat":     seat,
		"property": v.Apt.InternalName,
		"address":  addr,
	})
}

func (v *wizardView) formattedAddress() string {
	if v.Apt == nil {
		return ""
	}
	num := strings.TrimSpace(v.Apt.AddrHouseNo)
	if orient := strings.TrimSpace(v.Apt.AddrOrientNo); orient != "" {
		if num != "" {
			num += "/" + orient
		} else {
			num = orient
		}
	}
	var line1, line2 []string
	if s := strings.TrimSpace(v.Apt.AddrStreet); s != "" {
		line1 = append(line1, s)
	}
	if num != "" {
		line1 = append(line1, num)
	}
	if z := strings.TrimSpace(v.Apt.AddrZip); z != "" {
		line2 = append(line2, z)
	}
	if c := strings.TrimSpace(v.Apt.AddrObec); c != "" {
		line2 = append(line2, c)
	}
	var out []string
	if len(line1) > 0 {
		out = append(out, strings.Join(line1, " "))
	}
	if len(line2) > 0 {
		out = append(out, strings.Join(line2, " "))
	}
	return strings.Join(out, ", ")
}
