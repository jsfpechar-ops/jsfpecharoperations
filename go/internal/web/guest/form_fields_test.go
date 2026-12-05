package guest

import (
	"os"
	"regexp"
	"sort"
	"testing"
)

var formFieldNameRE = regexp.MustCompile(`name="([a-z_][a-z0-9_]*)"`)

func formTemplateFieldNames(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, m := range formFieldNameRE.FindAllStringSubmatch(string(raw), -1) {
		seen[m[1]] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

func TestGuestFormFieldNamesPresent(t *testing.T) {
	goNames, err := formTemplateFieldNames("templates/form_content.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{
		"_csrf", "_step", "birth_date", "child_sign_role", "doc_number",
		"first_name", "guest_id", "nationality", "party_size", "passport_photo",
		"purpose", "res_city", "res_country", "res_street", "sign_for_ids",
		"sign_for_role", "signature", "signed_by", "stay_from", "stay_to",
		"surname", "visa_number",
	}
	goSet := make(map[string]bool, len(goNames))
	for _, n := range goNames {
		goSet[n] = true
	}
	var missing []string
	for _, n := range wantNames {
		if !goSet[n] {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("Go form missing required field names: %v", missing)
	}
}
