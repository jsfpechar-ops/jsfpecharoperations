package pushsend

import "testing"

// Pins urgent push title/body strings hosts see on devices (#1434 sharpened copy).
func TestUrgentPushAlertCopy(t *testing.T) {
	flat := map[string]any{"property": "Flat A", "date": "10.12.2026", "deadline": "11.12.2026 08:00"}
	propertyOnly := map[string]any{"property": "Vinohrady"}

	for _, tc := range []struct {
		lang, kind string
		params     map[string]any
		title, body string
	}{
		{"en", "door_code", flat,
			"Door code missing",
			"Flat A (arrival 10.12.2026): door code still missing. Open to issue or enter one."},
		{"cs", "door_code", flat,
			"Chybí kód ke dveřím",
			"Flat A (příjezd 10.12.2026): chybí kód ke dveřím. Otevřete pro vydání nebo zadání."},
		{"en", "deadline_at_risk", flat,
			"Police deadline at risk",
			"Flat A (arrival 10.12.2026): guests not reported yet. Due 11.12.2026 08:00."},
		{"cs", "deadline_at_risk", flat,
			"Hrozí zmeškání lhůty pro policii",
			"Flat A (příjezd 10.12.2026): hosté zatím nejsou nahlášeni. Lhůta 11.12.2026 08:00."},
		{"en", "cancelled_with_guests", map[string]any{"property": "Flat A", "date": "10.12.2026"},
			"Cancelled stay had registered guests",
			"Flat A (10.12.2026): stay cancelled with registered guests; nothing will be reported."},
		{"cs", "cancelled_with_guests", map[string]any{"property": "Flat A", "date": "10.12.2026"},
			"Zrušený pobyt měl registrované hosty",
			"Flat A (10.12.2026): zrušený pobyt měl registrované hosty, nic se nenahlásí."},
		{"en", "filing_problem", propertyOnly,
			"Police report not accepted",
			"Vinohrady: UbyPort rejected the police report. Open to review and retry."},
		{"cs", "filing_problem", propertyOnly,
			"Hlášení policii nepřijato",
			"Vinohrady: UbyPort hlášení nepřijal. Otevřete pro kontrolu a opakování."},
	} {
		t.Run(tc.lang+"/"+tc.kind, func(t *testing.T) {
			gotTitle := catalog.T(tc.lang, "push.msg."+tc.kind+".title", tc.params)
			gotBody := catalog.T(tc.lang, "push.msg."+tc.kind+".body", tc.params)
			if gotTitle != tc.title || gotBody != tc.body {
				t.Fatalf("title/body:\n  got  %q\n       %q\n  want %q\n       %q",
					gotTitle, gotBody, tc.title, tc.body)
			}
		})
	}
}