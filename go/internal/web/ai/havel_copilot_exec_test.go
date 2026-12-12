package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var havelProposeParamKeys = []string{
	"property_id", "reservation_id", "cleaning_id", "alert_id", "legal_entity_id",
	"date_from", "date_to", "start_time", "end_time",
	"guests", "summary", "guest_email", "note",
	"stay_price", "buyer_name", "buyer_ico", "buyer_email", "period",
	"guide_url", "checkin_hour", "checkout_hour", "door_code_early_hours", "door_code_late_hours", "door_code_buffer_hours",
}

func havelExecFixtures(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := havelTestPool(t)
	havelExec(t, pool,
		`INSERT INTO user_account (id, username, password_hash, role, created_at, email, display_name) VALUES
		 (1, 'host', 'x', 'host', '2026-01-01', 'host@example.test', 'Anna'),
		 (2, 'other', 'x', 'host', '2026-01-01', 'other@example.test', 'Other')`,
		`INSERT INTO apartment (id, owner_user_id, internal_name, active, permalink_token, created_at) VALUES
		 (11, 1, 'Flat A', 1, 'toka', '2026-01-01'),
		 (12, 2, 'Other', 1, 'tokb', '2026-01-01')`,
		`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, summary, guest_email, host_note, status, source, created_at, updated_at) VALUES
		 (101, 11, 'havel-exec-1', '2026-12-10', '2026-12-11', 'Original guest', 'guest@example.test', 'Old note', 'active', 'manual', '2026-01-01', '2026-01-01'),
		 (102, 12, 'havel-exec-2', '2026-12-10', '2026-12-13', 'Foreign guest', '', '', 'active', 'manual', '2026-01-01', '2026-01-01')`,
	)
	return pool
}

func havelProposeToolSchema(t *testing.T) (map[string]any, string) {
	t.Helper()
	for _, def := range HavelCopilotTools() {
		if def.Name != "propose_action_plan" {
			continue
		}
		var schema map[string]any
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("propose_action_plan parameters are not valid JSON: %v", err)
		}
		return schema, def.Description
	}
	t.Fatal("propose_action_plan tool missing")
	return nil, ""
}

func havelObj(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("schema key %q is not an object", key)
	}
	return v
}

// assertNoUnionTypes fails when any "type" keyword is an array (for example
// ["integer","string"]), which sanitizeGeminiSchema does not normalise.
func assertNoUnionTypes(t *testing.T, v any, path string) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		if typ, ok := x["type"]; ok {
			switch typ.(type) {
			case string, map[string]any:
			default:
				t.Fatalf("%s.type is not a single string: %v", path, typ)
			}
		}
		for k, child := range x {
			assertNoUnionTypes(t, child, path+"."+k)
		}
	case []any:
		for _, child := range x {
			assertNoUnionTypes(t, child, path+"[]")
		}
	}
}

func havelFieldValue(fields []HavelField, name string) (string, bool) {
	for _, f := range fields {
		if f.Name == name {
			return f.Value, true
		}
	}
	return "", false
}

func TestHavelProposeActionPlanSchemaDocumentsParams(t *testing.T) {
	schema, desc := havelProposeToolSchema(t)
	if len(havelStepTiers) != 14 {
		t.Fatalf("havelStepTiers has %d step types, want 14", len(havelStepTiers))
	}
	for typ := range havelStepTiers {
		if !strings.Contains(desc, typ) {
			t.Errorf("tool description does not mention step type %q", typ)
		}
	}
	for _, key := range havelProposeParamKeys {
		if !strings.Contains(desc, key) {
			t.Errorf("tool description does not document param %q", key)
		}
	}

	items := havelObj(t, havelObj(t, havelObj(t, schema, "properties"), "steps"), "items")
	params := havelObj(t, havelObj(t, items, "properties"), "params")
	if _, set := params["additionalProperties"]; set {
		t.Fatal("params must not set additionalProperties")
	}
	props := havelObj(t, params, "properties")
	if len(props) != len(havelProposeParamKeys) {
		t.Fatalf("params.properties has %d keys, want %d", len(props), len(havelProposeParamKeys))
	}
	wantTypes := map[string]string{
		"property_id": "integer", "reservation_id": "string", "cleaning_id": "integer",
		"alert_id": "integer", "legal_entity_id": "integer", "date_from": "string",
		"date_to": "string", "start_time": "string", "end_time": "string", "guests": "integer",
		"summary": "string", "guest_email": "string", "note": "string", "stay_price": "string",
		"buyer_name": "string", "buyer_ico": "string", "buyer_email": "string", "period": "string",
		"guide_url": "string", "checkin_hour": "integer", "checkout_hour": "integer",
		"door_code_early_hours": "integer", "door_code_late_hours": "integer",
		"door_code_buffer_hours": "integer",
	}
	for key, want := range wantTypes {
		prop := havelObj(t, props, key)
		if got, _ := prop["type"].(string); got != want {
			t.Errorf("params.%s type = %v, want %s", key, prop["type"], want)
		}
	}
	assertNoUnionTypes(t, schema, "schema")

	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("schema does not re-marshal: %v", err)
	}
	var roundTrip map[string]any
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("schema does not round-trip: %v", err)
	}
}

func TestHavelNormalizeStepParamsAliasesAndISODates(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		in      map[string]any
		wantKey string
		want    string
	}{
		{"check_in alias", "create_stay", map[string]any{"check_in": "2026-12-08"}, "date_from", "2026-12-08"},
		{"checkout alias", "update_stay", map[string]any{"checkout": "2026-12-09"}, "date_to", "2026-12-09"},
		{"arrival_date alias", "create_stay", map[string]any{"arrival_date": "2026-12-08"}, "date_from", "2026-12-08"},
		{"departure alias", "create_stay", map[string]any{"departure": "2026-12-09"}, "date_to", "2026-12-09"},
		{"guest_name alias", "create_stay", map[string]any{"guest_name": "Jana"}, "summary", "Jana"},
		{"title alias", "update_stay", map[string]any{"title": "Jana"}, "summary", "Jana"},
		{"party_size alias", "create_stay", map[string]any{"party_size": float64(2)}, "guests", "2"},
		{"guest_count alias", "create_stay", map[string]any{"guest_count": float64(3)}, "guests", "3"},
		{"ISO check-in", "create_stay", map[string]any{"date_from": "2026-12-08T15:00:00Z"}, "date_from", "2026-12-08"},
		{"ISO check-out", "update_stay", map[string]any{"date_to": "2026-12-09T11:00:00Z"}, "date_to", "2026-12-09"},
		{"apartment_id to property_id", "create_stay", map[string]any{"apartment_id": float64(11)}, "property_id", "11"},
		{"stay_id to reservation_id", "update_stay", map[string]any{"stay_id": float64(101)}, "reservation_id", "101"},
		{"cleaning date alias", "create_cleaning", map[string]any{"date": "2026-12-08T09:00:00Z"}, "date_from", "2026-12-08"},
		{"cleaning scheduled_date alias", "create_cleaning", map[string]any{"scheduled_date": "2026-12-08"}, "date_from", "2026-12-08"},
		{"canonical date wins", "create_stay", map[string]any{"date_from": "2026-12-08", "check_in": "2026-01-01"}, "date_from", "2026-12-08"},
		{"canonical summary wins", "create_stay", map[string]any{"summary": "Canonical", "guest_name": "Alias"}, "summary", "Canonical"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := normalizeStepParams(c.typ, c.in)
			got := argStr(out, c.wantKey)
			if got != c.want {
				t.Fatalf("%s = %q, want %q (params %+v)", c.wantKey, got, c.want, out)
			}
		})
	}
	src := map[string]any{"check_in": "2026-12-08"}
	normalizeStepParams("create_stay", src)
	if _, changed := src["date_from"]; changed {
		t.Fatal("normalizeStepParams must return a copy, not mutate its input")
	}
}

func TestHavelCreateStayAcceptsStandardAliasAndISODates(t *testing.T) {
	pool := havelExecFixtures(t)
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
	cases := []struct {
		name        string
		params      map[string]any
		wantSummary string
	}{
		{"standard", map[string]any{"property_id": float64(11), "date_from": "2026-12-08", "date_to": "2026-12-09", "guests": float64(2), "summary": "Jana Dvorakova"}, "Jana Dvorakova"},
		{"aliases", map[string]any{"apartment_id": float64(11), "check_in": "2026-12-08", "check_out": "2026-12-09", "guest_name": "Jana", "guest_count": float64(2)}, "Jana"},
		{"ISO timestamps", map[string]any{"property_id": float64(11), "date_from": "2026-12-08T15:00:00Z", "date_to": "2026-12-09T11:00:00Z", "guests": float64(2), "summary": "Jana Dvorakova"}, "Jana Dvorakova"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			step, err := prepareProposalStep(context.Background(), tc, "create_stay", 1, c.params)
			if err != nil {
				t.Fatalf("prepare failed: %v", err)
			}
			if got := argStr(step.Params, "date_from"); got != "2026-12-08" {
				t.Fatalf("date_from = %q", got)
			}
			if got := argStr(step.Params, "date_to"); got != "2026-12-09" {
				t.Fatalf("date_to = %q", got)
			}
			if !strings.Contains(step.Detail, "2026-12-08 to 2026-12-09 (1 nights)") {
				t.Fatalf("detail = %q", step.Detail)
			}
			summary, ok := havelFieldValue(step.Editable, "summary")
			if !ok {
				t.Fatal("create_stay has no editable summary field")
			}
			if summary != c.wantSummary {
				t.Fatalf("editable summary = %q, want %q", summary, c.wantSummary)
			}
		})
	}
}

func TestHavelCreateStayInvalidDatesReturnActionableError(t *testing.T) {
	pool := havelExecFixtures(t)
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
	cases := []struct {
		name, from, to string
	}{
		{"reversed", "2026-12-09", "2026-12-08"},
		{"same day", "2026-12-09", "2026-12-09"},
		{"malformed", "08.12.2026", "09.12.2026"},
		{"missing", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			params := map[string]any{"property_id": float64(11), "date_from": c.from, "date_to": c.to}
			_, err := prepareProposalStep(context.Background(), tc, "create_stay", 1, params)
			if err == nil {
				t.Fatal("expected a date validation error")
			}
			msg := err.Error()
			for _, want := range []string{"date_from", "date_to", "create_stay"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q does not contain %q", msg, want)
				}
			}
			if !strings.Contains(msg, `date_from="`+c.from+`"`) || !strings.Contains(msg, `date_to="`+c.to+`"`) {
				t.Fatalf("error %q does not echo the received values", msg)
			}
		})
	}

	res := executeOneStep(context.Background(), pool, 1, "prop-bad", "create_stay",
		map[string]any{"property_id": int64(11), "date_from": "2026-12-09", "date_to": "2026-12-08"}, "", "2026-12-01T10:00:00Z")
	if res.OK {
		t.Fatal("executeOneStep must reject reversed dates")
	}
	var n int64
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM reservation WHERE apartment_id = 11 AND date_from = '2026-12-09'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("rejected create_stay must not insert a reservation")
	}
}

func persistExecTestProposal(t *testing.T, pool *pgxpool.Pool, p *HavelActionProposal) {
	t.Helper()
	p.OwnerUserID = 1
	saved, err := CopilotStore{Pool: pool}.SaveProposal(context.Background(), *p, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("save proposal: %v", err)
	}
	p.Revision = saved.Revision
}

func TestHavelCreateStayConfirmInsertsSummaryAndClearsOverrides(t *testing.T) {
	pool := havelExecFixtures(t)
	ctx := context.Background()
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
	step, err := prepareProposalStep(ctx, tc, "create_stay", 1, map[string]any{
		"property_id": float64(11), "date_from": "2026-12-08", "date_to": "2026-12-09",
		"guests": float64(2), "summary": "Old guest", "guest_email": "old@example.test", "note": "Old note",
	})
	if err != nil {
		t.Fatalf("prepare failed: %v", err)
	}
	proposal := HavelActionProposal{ID: "prop-confirm-1", Tier: 1, Steps: []HavelProposalStep{step}}
	persistExecTestProposal(t, pool, &proposal)
	overrides := map[string]string{
		"step_0_summary":     "Jana Dvorakova",
		"step_0_guests":      "3",
		"step_0_guest_email": "",
		"step_0_note":        "",
	}
	havelApproveForTest(t, 1, &proposal, overrides, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &proposal, nil, "", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), true)
	if !ok || len(results) != 1 || !results[0].OK {
		t.Fatalf("confirm failed: ok=%v results=%+v", ok, results)
	}
	rid, _ := results[0].Data["reservation_id"].(int64)
	if rid == 0 {
		t.Fatalf("no reservation_id in result data: %+v", results[0].Data)
	}

	var summary, dateFrom, dateTo, email, note string
	var guests int64
	if err := pool.QueryRow(ctx,
		`SELECT COALESCE(summary,''), declared_guests, date_from, date_to, COALESCE(guest_email,''), COALESCE(host_note,'')
		 FROM reservation WHERE id = $1`, rid,
	).Scan(&summary, &guests, &dateFrom, &dateTo, &email, &note); err != nil {
		t.Fatal(err)
	}
	if summary != "Jana Dvorakova" {
		t.Errorf("summary = %q", summary)
	}
	if guests != 3 {
		t.Errorf("declared_guests = %d, want 3", guests)
	}
	if dateFrom != "2026-12-08" || dateTo != "2026-12-09" {
		t.Errorf("dates = %s..%s", dateFrom, dateTo)
	}
	if email != "" {
		t.Errorf("guest_email = %q, want cleared", email)
	}
	if note != "" {
		t.Errorf("host_note = %q, want cleared", note)
	}
}

func TestHavelUpdateStayValidatesDatesAndUpdatesSummary(t *testing.T) {
	pool := havelExecFixtures(t)
	ctx := context.Background()
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}

	if _, err := prepareProposalStep(ctx, tc, "update_stay", 1, map[string]any{"reservation_id": int64(101), "date_from": "2026-12-12"}); err == nil {
		t.Fatal("update_stay must reject date_from after the stored date_to")
	}
	if _, err := prepareProposalStep(ctx, tc, "update_stay", 1, map[string]any{"reservation_id": int64(101), "date_to": "2026-12-1"}); err == nil {
		t.Fatal("update_stay must reject a malformed date_to")
	}
	partial, err := prepareProposalStep(ctx, tc, "update_stay", 1, map[string]any{"reservation_id": int64(101), "date_to": "2026-12-14"})
	if err != nil {
		t.Fatalf("partial date update rejected: %v", err)
	}
	if v, _ := havelFieldValue(partial.Editable, "date_from"); v != "2026-12-10" {
		t.Errorf("editable date_from = %q, want stored 2026-12-10", v)
	}
	if v, _ := havelFieldValue(partial.Editable, "date_to"); v != "2026-12-14" {
		t.Errorf("editable date_to = %q, want 2026-12-14", v)
	}
	for _, name := range []string{"summary", "guests", "guest_email", "note"} {
		if _, ok := havelFieldValue(partial.Editable, name); !ok {
			t.Errorf("update_stay has no editable %q field", name)
		}
	}

	upd := executeOneStep(ctx, pool, 1, "prop-u", "update_stay",
		map[string]any{"reservation_id": int64(101), "date_from": "2026-12-09", "date_to": "2026-12-11", "summary": "Renamed Guest"},
		"", "2026-12-01T10:00:00Z")
	if !upd.OK {
		t.Fatalf("valid update failed: %+v", upd)
	}
	var dateFrom, dateTo, summary string
	if err := pool.QueryRow(ctx, `SELECT date_from, date_to, COALESCE(summary,'') FROM reservation WHERE id = 101`).Scan(&dateFrom, &dateTo, &summary); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2026-12-09" || dateTo != "2026-12-11" || summary != "Renamed Guest" {
		t.Fatalf("after update: %s..%s summary=%q", dateFrom, dateTo, summary)
	}

	reversed := executeOneStep(ctx, pool, 1, "prop-u", "update_stay",
		map[string]any{"reservation_id": int64(101), "date_from": "2026-12-12"}, "", "2026-12-01T10:00:00Z")
	if reversed.OK {
		t.Fatal("reversed update must fail")
	}
	malformed := executeOneStep(ctx, pool, 1, "prop-u", "update_stay",
		map[string]any{"reservation_id": int64(101), "date_to": "11.12.2026"}, "", "2026-12-01T10:00:00Z")
	if malformed.OK {
		t.Fatal("malformed update must fail")
	}
	if err := pool.QueryRow(ctx, `SELECT date_from, date_to FROM reservation WHERE id = 101`).Scan(&dateFrom, &dateTo); err != nil {
		t.Fatal(err)
	}
	if dateFrom != "2026-12-09" || dateTo != "2026-12-11" {
		t.Fatalf("rejected update changed dates to %s..%s", dateFrom, dateTo)
	}

	foreign := executeOneStep(ctx, pool, 1, "prop-u", "update_stay",
		map[string]any{"reservation_id": int64(102), "summary": "Hijack"}, "", "2026-12-01T10:00:00Z")
	if foreign.OK {
		t.Fatal("update_stay must not touch another owner's stay")
	}
}

func TestHavelUpdatePropertyNotesSetsHoursAndRejectsInvalid(t *testing.T) {
	pool := havelExecFixtures(t)
	ctx := context.Background()
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}

	invalid := []map[string]any{
		{"property_id": int64(11), "checkin_hour": "24"},
		{"property_id": int64(11), "checkout_hour": "-1"},
		{"property_id": int64(11), "door_code_buffer_hours": "2"},
		{"property_id": int64(11), "door_code_early_hours": "7"},
		{"property_id": int64(11), "door_code_late_hours": "-1"},
		{"property_id": int64(11)},
	}
	for i, params := range invalid {
		if _, err := prepareProposalStep(ctx, tc, "update_property_notes", 1, params); err == nil {
			t.Errorf("prepare case %d: expected rejection for %+v", i, params)
		}
		if res := executeOneStep(ctx, pool, 1, "prop-n", "update_property_notes", params, "", "2026-12-01T10:00:00Z"); res.OK {
			t.Errorf("exec case %d: expected rejection for %+v", i, params)
		}
	}

	valid := map[string]any{
		"property_id": int64(11), "checkin_hour": "0", "checkout_hour": "11",
		"door_code_buffer_hours": "0", "guide_url": "https://guide.example.test/flat-a",
	}
	if _, err := prepareProposalStep(ctx, tc, "update_property_notes", 1, valid); err != nil {
		t.Fatalf("prepare valid notes failed: %v", err)
	}
	res := executeOneStep(ctx, pool, 1, "prop-n", "update_property_notes", valid, "", "2026-12-01T10:00:00Z")
	if !res.OK {
		t.Fatalf("exec valid notes failed: %+v", res)
	}
	var checkin, checkout, buffer int64
	var guide string
	if err := pool.QueryRow(ctx,
		`SELECT COALESCE(checkin_hour,-1), COALESCE(checkout_hour,-1), COALESCE(door_code_buffer_hours,-1), COALESCE(guide_external_url,'')
		 FROM apartment WHERE id = 11`,
	).Scan(&checkin, &checkout, &buffer, &guide); err != nil {
		t.Fatal(err)
	}
	if checkin != 0 || checkout != 11 || buffer != 0 {
		t.Fatalf("hours = %d/%d/%d, want 0/11/0", checkin, checkout, buffer)
	}
	if guide != "https://guide.example.test/flat-a" {
		t.Fatalf("guide url = %q", guide)
	}

	asym := map[string]any{"property_id": int64(11), "door_code_early_hours": "6", "door_code_late_hours": "0"}
	if _, err := prepareProposalStep(ctx, tc, "update_property_notes", 1, asym); err != nil {
		t.Fatalf("prepare asymmetric hours failed: %v", err)
	}
	if res := executeOneStep(ctx, pool, 1, "prop-n", "update_property_notes", asym, "", "2026-12-01T10:00:00Z"); !res.OK {
		t.Fatalf("exec asymmetric hours failed: %+v", res)
	}
	var early, late int64
	if err := pool.QueryRow(ctx,
		`SELECT door_code_early_hours, door_code_late_hours FROM apartment WHERE id = 11`,
	).Scan(&early, &late); err != nil {
		t.Fatal(err)
	}
	if early != 6 || late != 0 {
		t.Fatalf("early/late hours = %d/%d, want 6/0", early, late)
	}

	bad := executeOneStep(ctx, pool, 1, "prop-n", "update_property_notes",
		map[string]any{"property_id": int64(11), "checkout_hour": "24"}, "", "2026-12-01T10:00:00Z")
	if bad.OK {
		t.Fatal("checkout_hour 24 must be rejected")
	}
	foreign := executeOneStep(ctx, pool, 1, "prop-n", "update_property_notes",
		map[string]any{"property_id": int64(12), "checkin_hour": "9"}, "", "2026-12-01T10:00:00Z")
	if foreign.OK {
		t.Fatal("update_property_notes must not touch another owner's property")
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(checkout_hour,-1) FROM apartment WHERE id = 11`).Scan(&checkout); err != nil {
		t.Fatal(err)
	}
	if checkout != 11 {
		t.Fatalf("rejected update changed checkout_hour to %d", checkout)
	}
}

func TestHavelPropertyNotesAsymmetricHourRange(t *testing.T) {
	ok := []struct {
		name        string
		params      map[string]any
		early, late int64
	}{
		{"zero early and late", map[string]any{"door_code_early_hours": "0", "door_code_late_hours": "0"}, 0, 0},
		{"six early and late", map[string]any{"door_code_early_hours": "6", "door_code_late_hours": "6"}, 6, 6},
		{"asymmetric six and zero", map[string]any{"door_code_early_hours": "6", "door_code_late_hours": "0"}, 6, 0},
		{"buffer alias fills both", map[string]any{"door_code_buffer_hours": "1"}, 1, 1},
		{"explicit early wins over buffer alias", map[string]any{"door_code_early_hours": "4", "door_code_buffer_hours": "1"}, 4, 1},
	}
	for _, tc := range ok {
		u, err := parsePropertyNotes(tc.params)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if u.earlyHours == nil || u.lateHours == nil || *u.earlyHours != tc.early || *u.lateHours != tc.late {
			t.Errorf("%s: early/late hours do not match %d/%d", tc.name, tc.early, tc.late)
		}
	}

	bad := []map[string]any{
		{"door_code_early_hours": "7"},
		{"door_code_late_hours": "7"},
		{"door_code_early_hours": "-1"},
		{"door_code_late_hours": "-1", "door_code_early_hours": "0"},
		{"door_code_early_hours": "1.5"},
		{"door_code_buffer_hours": "2"},
		{},
	}
	for i, params := range bad {
		if _, err := parsePropertyNotes(params); err == nil {
			t.Errorf("case %d: expected rejection for %+v", i, params)
		}
	}
}

func TestHavelSyncCalendarsRunsRealSync(t *testing.T) {
	pool := havelExecFixtures(t)
	ctx := context.Background()
	now := "2026-12-01T10:00:00Z"

	res := executeOneStep(ctx, pool, 1, "prop-s", "sync_calendars", map[string]any{}, "", now)
	if !res.OK {
		t.Fatalf("owner-wide sync failed: %+v", res)
	}
	if res.Label != "Synced 0 calendar feed(s)" {
		t.Fatalf("label = %q", res.Label)
	}
	var lastSync string
	if err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'last_ical_sync'`).Scan(&lastSync); err != nil {
		t.Fatalf("last_ical_sync not written: %v", err)
	}
	if lastSync == "" {
		t.Fatal("last_ical_sync is empty")
	}

	owned := executeOneStep(ctx, pool, 1, "prop-s", "sync_calendars", map[string]any{"property_id": int64(11)}, "", now)
	if !owned.OK {
		t.Fatalf("per-property sync failed: %+v", owned)
	}
	foreign := executeOneStep(ctx, pool, 1, "prop-s", "sync_calendars", map[string]any{"property_id": int64(12)}, "", now)
	if !foreign.OK {
		t.Fatalf("foreign property should fall back to owner sync: %+v", foreign)
	}
}

func TestHavelDoorCodeProposalsRequireOwnedStay(t *testing.T) {
	pool := havelExecFixtures(t)
	tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
	for _, typ := range []string{"queue_door_code", "revoke_door_code"} {
		owned, err := prepareProposalStep(context.Background(), tc, typ, 2, map[string]any{"reservation_id": int64(101)})
		if err != nil {
			t.Fatalf("%s on owned stay rejected: %v", typ, err)
		}
		if !strings.Contains(owned.Title, "stay #101") {
			t.Errorf("%s title = %q", typ, owned.Title)
		}
		for _, rid := range []int64{102, 999} {
			if _, err := prepareProposalStep(context.Background(), tc, typ, 2, map[string]any{"reservation_id": rid}); err == nil {
				t.Errorf("%s must reject reservation %d", typ, rid)
			}
		}
	}
}

func TestHavelStayFeeDraftPassesValidPeriod(t *testing.T) {
	ctx := context.Background()
	ts := "2026-12-01T10:00:00Z"
	cases := map[string]string{
		"2026-11": "/stay-fees?month=2026-11",
		"2026-1":  "/stay-fees",
		"2026-13": "/stay-fees",
		"":        "/stay-fees",
	}
	for period, want := range cases {
		params := map[string]any{}
		if period != "" {
			params["period"] = period
		}
		res := executeOneStep(ctx, nil, 1, "prop-f", "prepare_stay_fee_draft", params, "", ts)
		if !res.OK || res.NavigateTo != want {
			t.Errorf("period %q: navigate = %q, want %q", period, res.NavigateTo, want)
		}
	}
}

func TestHavelMergeStepOverridesClearsOptionalFields(t *testing.T) {
	base := map[string]any{
		"summary": "Old", "guest_email": "old@example.test", "note": "old note",
		"stay_price": "4000", "guests": "2", "property_id": int64(11),
	}
	over := map[string]string{
		"step_0_summary":     "",
		"step_0_guest_email": "  ",
		"step_0_note":        "",
		"step_0_stay_price":  "",
		"step_0_guests":      "",
		"step_0_start_time":  "",
		"step_0__csrf":       "tok",
		"_csrf":              "tok",
		"buyer_name":         "Jan Novak",
	}
	m0 := mergeStepOverrides(base, over, 0)
	for _, key := range []string{"summary", "guest_email", "note"} {
		v, ok := m0[key]
		if !ok || v != "" {
			t.Errorf("%s = %v (present=%v), want explicit empty clear", key, v, ok)
		}
	}
	if m0["stay_price"] != "4000" || m0["guests"] != "2" {
		t.Errorf("required keys overwritten by blank override: stay_price=%v guests=%v", m0["stay_price"], m0["guests"])
	}
	if _, ok := m0["_csrf"]; ok {
		t.Error("_csrf must never reach step params")
	}
	if m0["buyer_name"] != "Jan Novak" {
		t.Errorf("unprefixed override on step 0 ignored: %v", m0["buyer_name"])
	}
	if _, ok := m0["start_time"]; ok {
		t.Error("blank start_time must not invent a key that base never had")
	}
	if m0["property_id"] != int64(11) {
		t.Errorf("property_id changed: %v", m0["property_id"])
	}
	m1 := mergeStepOverrides(base, over, 1)
	if _, ok := m1["buyer_name"]; ok {
		t.Error("unprefixed override must apply to step 0 only")
	}
}

func TestHavelUpdateStayDateOnlyKeepsStoredText(t *testing.T) {
	ctx := context.Background()
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	assertStoredText := func(t *testing.T, pool *pgxpool.Pool, wantSummary, wantEmail, wantNote, wantTo string) {
		t.Helper()
		var summary, email, note, dateTo string
		if err := pool.QueryRow(ctx,
			`SELECT COALESCE(summary,''), COALESCE(guest_email,''), COALESCE(host_note,''), date_to FROM reservation WHERE id = 101`,
		).Scan(&summary, &email, &note, &dateTo); err != nil {
			t.Fatal(err)
		}
		if summary != wantSummary || email != wantEmail || note != wantNote || dateTo != wantTo {
			t.Fatalf("stored summary=%q email=%q note=%q date_to=%s; want %q %q %q %s",
				summary, email, note, dateTo, wantSummary, wantEmail, wantNote, wantTo)
		}
	}

	t.Run("form submitted as rendered keeps stored text", func(t *testing.T) {
		pool := havelExecFixtures(t)
		tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
		step, err := prepareProposalStep(ctx, tc, "update_stay", 1, map[string]any{"reservation_id": int64(101), "date_to": "2026-12-12"})
		if err != nil {
			t.Fatalf("prepare failed: %v", err)
		}
		form := map[string]string{}
		for _, f := range step.Editable {
			form["step_0_"+f.Name] = f.Value
		}
		if form["step_0_summary"] != "Original guest" || form["step_0_note"] != "Old note" || form["step_0_guest_email"] != "guest@example.test" {
			t.Fatalf("card not pre-filled from stored stay: %+v", form)
		}
		form["step_0_date_to"] = "2026-12-12"
		proposal := HavelActionProposal{ID: "prop-dateonly-form", Tier: 1, Steps: []HavelProposalStep{step}}
		persistExecTestProposal(t, pool, &proposal)
		havelApproveForTest(t, 1, &proposal, form, ts)
		results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &proposal, nil, "", ts, true)
		if !ok || len(results) != 1 || !results[0].OK {
			t.Fatalf("confirm failed: ok=%v results=%+v", ok, results)
		}
		assertStoredText(t, pool, "Original guest", "guest@example.test", "Old note", "2026-12-12")
	})

	t.Run("blank inputs for fields not in params keep stored text", func(t *testing.T) {
		pool := havelExecFixtures(t)
		proposal := HavelActionProposal{ID: "prop-dateonly-blank", Tier: 1, Steps: []HavelProposalStep{{
			Type: "update_stay", Tier: 1, Params: map[string]any{"reservation_id": int64(101), "date_to": "2026-12-13"},
		}}}
		overrides := map[string]string{
			"step_0_date_to":     "2026-12-13",
			"step_0_summary":     "",
			"step_0_note":        "",
			"step_0_guest_email": "",
		}
		persistExecTestProposal(t, pool, &proposal)
		havelApproveForTest(t, 1, &proposal, overrides, ts)
		results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &proposal, nil, "", ts, true)
		if !ok || len(results) != 1 || !results[0].OK {
			t.Fatalf("confirm failed: ok=%v results=%+v", ok, results)
		}
		assertStoredText(t, pool, "Original guest", "guest@example.test", "Old note", "2026-12-13")
	})

	t.Run("host clearing a pre-filled field clears it", func(t *testing.T) {
		pool := havelExecFixtures(t)
		tc := &CopilotToolContext{Pool: pool, OwnerID: 1}
		step, err := prepareProposalStep(ctx, tc, "update_stay", 1, map[string]any{"reservation_id": int64(101), "date_to": "2026-12-12"})
		if err != nil {
			t.Fatalf("prepare failed: %v", err)
		}
		proposal := HavelActionProposal{ID: "prop-dateonly-clear", Tier: 1, Steps: []HavelProposalStep{step}}
		persistExecTestProposal(t, pool, &proposal)
		overrides := map[string]string{"step_0_date_to": "2026-12-12", "step_0_summary": "", "step_0_note": "", "step_0_guest_email": ""}
		havelApproveForTest(t, 1, &proposal, overrides, ts)
		results, _, ok := ExecuteActionProposalWithConfirm(ctx, pool, 1, &proposal, nil, "", ts, true)
		if !ok || len(results) != 1 || !results[0].OK {
			t.Fatalf("confirm failed: ok=%v results=%+v", ok, results)
		}
		assertStoredText(t, pool, "", "", "", "2026-12-12")
	})
}
