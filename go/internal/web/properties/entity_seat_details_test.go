package properties

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// seatDetailsRE matches the registered-seat <details> the Ultra redesign made
// collapsible. Group 1 is the attribute tail, so " open" shows when it is open.
var seatDetailsRE = regexp.MustCompile(`<details class="ui-details-box entity-seat-details"( open)?>`)

// seatDetailsState returns (present, open) for the first seat block in body.
func seatDetailsState(body string) (bool, bool) {
	m := seatDetailsRE.FindStringSubmatch(body)
	if m == nil {
		return false, false
	}
	return true, m[1] == " open"
}

// TestEntitySeatDetailsStates pins the collapsible seat block against the
// add form, the editor, the ARES failure and the blank-seat case. The golden
// test skips this block, so these assertions are its only check.
func TestEntitySeatDetailsStates(t *testing.T) {
	pool := testPool(t)
	seedHosts(t, pool)
	fakeARES(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux := http.NewServeMux()
	RegisterLists(mux, noWrap, pool, testEnv, testClock)
	RegisterEntities(mux, noWrap, pool, testEnv, testClock)
	mustExec(t, pool, `INSERT INTO legal_entity (id, owner_user_id, name, seat, ico, contact_email, created_at) VALUES
		(130301, 130001, 'Seated', 'Praha 1', '12345679', 'm@example.com', $1),
		(130302, 130001, 'Seatless', '', NULL, 'm@example.com', $1)`, stamp0)

	// Add form, nothing typed: the seat is blank, so the block opens and the required seat input is visible.
	body := getAs(t, mux, "/entities", 130001, 0, nil).Body.String()
	present, open := seatDetailsState(body)
	if !present || !open {
		t.Fatalf("add form: seat block present=%v open=%v, want open", present, open)
	}
	if !strings.Contains(body, `id="new_seat" name="seat" autocomplete="street-address" autocapitalize="words" required`) {
		t.Error("add form: the required seat input is missing from the open block")
	}
	if !strings.Contains(body, "<summary>") {
		t.Error("add form: the seat block has no summary")
	}

	// A failed ARES lookup on the add form keeps the block open and says so.
	body = post(t, mux, "/entities", 130001, 0, "en", url.Values{"fill_from_register": {"1"}, "ico": {"12345678"}}).Body.String()
	if present, open = seatDetailsState(body); !present || !open {
		t.Errorf("ARES failure: seat block present=%v open=%v, want open", present, open)
	}
	if !strings.Contains(body, "The register didn&#39;t answer") {
		t.Error("ARES failure: the register message is missing")
	}

	// The editor of a business with a stored seat: closed, with the seat value and the required input inside.
	body = getAs(t, mux, "/entities?edit=130301", 130001, 0, nil).Body.String()
	if present, open = seatDetailsState(body); !present || open {
		t.Errorf("editor with a seat: present=%v open=%v, want closed", present, open)
	}
	if !strings.Contains(body, `id="edit_seat" name="seat" autocomplete="street-address" autocapitalize="words" required value="Praha 1"`) {
		t.Error("editor with a seat: the stored seat is not in the closed block")
	}

	// The editor of a business without a seat: the block opens, so the host sees the field it must fill.
	body = getAs(t, mux, "/entities?edit=130302", 130001, 0, nil).Body.String()
	if present, open = seatDetailsState(body); !present || !open {
		t.Errorf("editor without a seat: present=%v open=%v, want open", present, open)
	}
}
