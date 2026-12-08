package pushsend

import (
	"strings"
	"testing"
)

// TestUrgentPushAlertCopy pins en/cs operator push strings sharpened in #1434 / 2122.
// Regressions here show up as vague or English-only alerts on host phones.
func TestUrgentPushAlertCopy(t *testing.T) {
	f := newFixture(t)
	endpoint := f.serve(201)
	subEN := f.addDevice(endpoint+"/en", 0)
	subCS := f.addDevice(endpoint+"/cs", 0)
	f.exec(`UPDATE push_subscription SET lang = 'cs' WHERE id = $1`, subCS)

	cases := []struct {
		lang   string
		sub    int64
		kind   string
		params string
		tag    string
		want   string
	}{
		{
			lang: "en", sub: subEN, kind: "door_code",
			params: `{"property": "Studio Lípa", "date": "10.12.2026"}`,
			tag:    "door_code:101",
			want:   `{"title": "Door code missing", "body": "Studio Lípa (arrival 10.12.2026): door code still missing. Open to issue or enter one.", "url": "/", "tag": "door_code:101", "lang": "en"}`,
		},
		{
			lang: "cs", sub: subCS, kind: "door_code",
			params: `{"property": "Studio Lípa", "date": "10.12.2026"}`,
			tag:    "door_code:102",
			want:   `{"title": "Chybí kód ke dveřím", "body": "Studio Lípa (příjezd 10.12.2026): chybí kód ke dveřím. Otevřete pro vydání nebo zadání.", "url": "/", "tag": "door_code:102", "lang": "cs"}`,
		},
		{
			lang: "en", sub: subEN, kind: "deadline_at_risk",
			params: `{"property": "Vinohrady", "date": "10.12.2026", "deadline": "11.12.2026 18:00"}`,
			tag:    "deadline_at_risk:201",
			want:   `{"title": "Police deadline at risk", "body": "Vinohrady (arrival 10.12.2026): guests not reported yet. Due 11.12.2026 18:00.", "url": "/", "tag": "deadline_at_risk:201", "lang": "en"}`,
		},
		{
			lang: "cs", sub: subCS, kind: "deadline_at_risk",
			params: `{"property": "Vinohrady", "date": "10.12.2026", "deadline": "11.12.2026 18:00"}`,
			tag:    "deadline_at_risk:202",
			want:   `{"title": "Hrozí zmeškání lhůty pro policii", "body": "Vinohrady (příjezd 10.12.2026): hosté zatím nejsou nahlášeni. Lhůta 11.12.2026 18:00.", "url": "/", "tag": "deadline_at_risk:202", "lang": "cs"}`,
		},
		{
			lang: "en", sub: subEN, kind: "cancelled_with_guests",
			params: `{"property": "Karlín", "date": "08.12.2026"}`,
			tag:    "cancelled_with_guests:301",
			want:   `{"title": "Cancelled stay had registered guests", "body": "Karlín (08.12.2026): stay cancelled with registered guests; nothing will be reported.", "url": "/", "tag": "cancelled_with_guests:301", "lang": "en"}`,
		},
		{
			lang: "cs", sub: subCS, kind: "cancelled_with_guests",
			params: `{"property": "Karlín", "date": "08.12.2026"}`,
			tag:    "cancelled_with_guests:302",
			want:   `{"title": "Zrušený pobyt měl registrované hosty", "body": "Karlín (08.12.2026): zrušený pobyt měl registrované hosty, nic se nenahlásí.", "url": "/", "tag": "cancelled_with_guests:302", "lang": "cs"}`,
		},
	}

	for _, tc := range cases {
		name := tc.lang + "_" + tc.kind
		t.Run(name, func(t *testing.T) {
			f.queue(tc.sub, tc.kind, tc.params, tc.tag, 0, testNow)
			f.expect(name+" sent", f.drain()["sent"], 1)
			plain := string(decryptBody(t, f.got, f.ua.Bytes(), f.auth))
			if plain != tc.want {
				t.Fatalf("payload mismatch:\ngot  %s\nwant %s", plain, tc.want)
			}
			if !strings.Contains(plain, `"lang": "`+tc.lang+`"`) {
				t.Fatalf("lang tag missing in %s", plain)
			}
		})
	}
}
