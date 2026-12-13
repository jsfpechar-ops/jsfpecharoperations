package billing

import "testing"

// TestM11UltraCheckoutRequiresPMSEnabledAcrossAllFlagCombos covers matrix R04:
//   - All 4 combinations of UBYHOST_PMS_ENABLED x UBYHOST_ULTRA_PUBLIC,
//     pilot allowlist, and existing Ultra account management/downgrade.
func TestM11UltraCheckoutRequiresPMSEnabledAcrossAllFlagCombos(t *testing.T) {
	makeEnv := func(pms, pub, emails string) func(string) string {
		return func(k string) string {
			switch k {
			case "UBYHOST_PMS_ENABLED", "UBYHOST_ULTRA_ENABLED":
				return pms
			case "UBYHOST_ULTRA_PUBLIC":
				return pub
			case "UBYHOST_PMS_EMAILS":
				return emails
			}
			return ""
		}
	}
	existingUltra := &BillingAccount{Plan: "ultra", Status: "active"}

	cases := []struct {
		name      string
		pms, pub  string
		emails    string
		acc       *BillingAccount
		user      string
		wantUltra bool
	}{
		{"pms=0 pub=0", "0", "0", "", nil, "u@ex.test", false},
		{"pms=0 pub=1 blocks selling unavailable Ultra", "0", "1", "", nil, "u@ex.test", false},
		{"pms=0 pub=1 pilot still blocked", "0", "1", "pilot@ex.test", nil, "pilot@ex.test", false},
		{"pms=0 existing Ultra can downgrade to standard/max", "0", "1", "", existingUltra, "u@ex.test", false},
		{"pms=1 pub=0 non-pilot blocked", "1", "0", "pilot@ex.test", nil, "other@ex.test", false},
		{"pms=1 pub=0 pilot allowed", "1", "0", "pilot@ex.test", nil, "pilot@ex.test", true},
		{"pms=1 pub=0 existing Ultra allowed", "1", "0", "", existingUltra, "u@ex.test", true},
		{"pms=1 pub=1 public checkout allowed", "1", "1", "", nil, "u@ex.test", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := makeEnv(tc.pms, tc.pub, tc.emails)
			got := PlanEligible("ultra", tc.acc, tc.user, env)
			if got != tc.wantUltra {
				t.Fatalf("PlanEligible(ultra) = %v, want %v", got, tc.wantUltra)
			}
			// Standard and Max always remain eligible so existing Ultra accounts can downgrade.
			if !PlanEligible("standard", tc.acc, tc.user, env) || !PlanEligible("max", tc.acc, tc.user, env) {
				t.Fatalf("standard/max must always remain eligible for downgrade/account management")
			}
		})
	}
}
