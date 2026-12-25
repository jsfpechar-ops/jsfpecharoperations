package ubyport

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
)

func unlTestApartment() Apartment {
	return Apartment{
		UbyIdub: "123456", UbyMark: "ub", UbyName: "Penzion Řehoř", UbyContact: "host@example.cz",
		AddrOkres: "Praha", AddrObec: "Praha", AddrObecCast: "Žižkov", AddrStreet: "Dlouhá",
		AddrHouseNo: "12", AddrOrientNo: "3a", AddrZip: "110 00",
	}
}

func decodeUNL(t *testing.T, b []byte) string {
	t.Helper()
	s, err := charmap.Windows1250.NewDecoder().Bytes(b)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return string(s)
}

func unlLines(t *testing.T, b []byte) []string {
	t.Helper()
	text := decodeUNL(t, b)
	if !strings.HasSuffix(text, "\r\n") {
		t.Fatalf("file must end with CRLF: %q", text)
	}
	if strings.Count(text, "\n") != strings.Count(text, "\r\n") {
		t.Fatalf("bare LF found: %q", text)
	}
	return strings.Split(strings.TrimSuffix(text, "\r\n"), "\r\n")
}

func TestBuildUNLRecordAHasSixteenFields(t *testing.T) {
	at := time.Date(2026, 12, 19, 21, 19, 5, 0, time.UTC)
	out, err := BuildUNL(unlTestApartment(), Reservation{}, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	lines := unlLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("want 1 line, got %d", len(lines))
	}
	f := strings.Split(lines[0], "|")
	if len(f) != 16 || strings.Count(lines[0], "|") != 15 {
		t.Fatalf("record A fields=%d: %q", len(f), lines[0])
	}
	if f[0] != "A" || f[1] != "2" || f[2] != "123456" || f[3] != "UB" {
		t.Errorf("record A prefix: %q", lines[0])
	}
	if f[4] != "Penzion Řehoř" || f[8] != "Žižkov" || f[9] != "Dlouhá" {
		t.Errorf("diacritics lost: %q", lines[0])
	}
	if f[10] != "12" || f[11] != "3A" || f[12] != "11000" {
		t.Errorf("address fields: %q", lines[0])
	}
	if f[13] != "2026.12.19 22:19:05" {
		t.Errorf("export timestamp in Prague time: %q", f[13])
	}
	if f[14] != "" || f[15] != "" {
		t.Errorf("trailing empty fields: %q", lines[0])
	}
}

func TestBuildUNLGuestRecordFormatting(t *testing.T) {
	apt := unlTestApartment()
	res := Reservation{DateFrom: "2026-07-01", DateTo: "2026-07-05"}
	guests := []Guest{
		{Surname: "Řehoř", FirstName: "Žižka", BirthDate: "03021980", Nationality: "ukr",
			DocNumber: "AB 12 34", VisaNumber: "C 99 1", ResStreet: "Hlavní 1", ResCity: "Kyjev",
			ResCountry: "ukr", Purpose: " 7 ", Note: "late"},
		{Surname: "Novak", FirstName: "Jan", Nationality: "CZE", BirthDate: "01011970"},
		{Surname: "Smith", FirstName: "Ann", Nationality: "gbr", StayFrom: "2026-07-02", StayTo: "2026-07-03"},
	}
	at := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	out, err := BuildUNL(apt, res, guests, at)
	if err != nil {
		t.Fatal(err)
	}
	lines := unlLines(t, out)
	if len(lines) != 3 {
		t.Fatalf("want A + 2 U (CZE skipped), got %d lines: %q", len(lines), lines)
	}
	for _, l := range lines {
		if got := strings.Count(l, "|"); got != 15 {
			t.Errorf("line has %d pipes: %q", got, l)
		}
	}
	u1 := strings.Split(lines[1], "|")
	want1 := []string{"U", "01.07.2026", "05.07.2026", "ŘEHOŘ", "ŽIŽKA", "", "03.02.1980", "", "", "UKR",
		"Hlavní 1, Kyjev, UKR-Ukrajina", "AB1234", "C991", "7", "", "late"}
	assertFields(t, u1, want1)
	u2 := strings.Split(lines[2], "|")
	assertFields(t, u2, []string{"U", "02.07.2026", "03.07.2026", "SMITH", "ANN", "", "", "", "", "GBR",
		"", "", "", "", "", ""})
}

func assertFields(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != 16 || len(want) != 16 {
		t.Fatalf("field count got=%d want=%d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("field %d = %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestBuildUNLCzechDiacriticsRoundTrip(t *testing.T) {
	guests := []Guest{{Surname: "Řehoř", FirstName: "Žižka", Nationality: "SVK", ResStreet: "Dlouhá 5"}}
	out, err := BuildUNL(unlTestApartment(), Reservation{}, guests, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "Ř") {
		t.Fatal("output must not be UTF-8")
	}
	text := decodeUNL(t, out)
	for _, s := range []string{"Penzion Řehoř", "Žižkov", "Dlouhá", "ŘEHOŘ", "ŽIŽKA"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q lost in round trip", s)
		}
	}
}

func TestBuildUNLSanitizesSeparatorsAndNewlines(t *testing.T) {
	apt := unlTestApartment()
	apt.UbyName = "  A|B\rC\nD  "
	guests := []Guest{{Surname: "Pi|pe", FirstName: "Ta\nb", Nationality: "POL", Note: "x|y\r\nz", DocNumber: "1|2"}}
	out, err := BuildUNL(apt, Reservation{}, guests, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lines := unlLines(t, out)
	if strings.Count(lines[0], "|") != 15 || strings.Count(lines[1], "|") != 15 {
		t.Fatalf("separator leaked into fields: %q", lines)
	}
	f := strings.Split(lines[0], "|")
	if f[4] != "ABC, D" {
		t.Errorf("ubytovatel = %q, want %q", f[4], "ABC, D")
	}
	u := strings.Split(lines[1], "|")
	if u[3] != "PIPE" || u[4] != "TA, B" || u[15] != "xy, z" || u[11] != "12" {
		t.Errorf("guest sanitised wrongly: %q", lines[1])
	}
}

func TestBuildUNLFieldLengths(t *testing.T) {
	long := strings.Repeat("Ž", 80)
	g := Guest{Surname: long, FirstName: long, Nationality: "usa", Purpose: "123", DocNumber: long, VisaNumber: long, Note: strings.Repeat("Ž", 300)}
	out, err := BuildUNL(Apartment{UbyName: long, UbyContact: long, UbyIdub: long, AddrZip: "12 3456"}, Reservation{}, []Guest{g}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lines := unlLines(t, out)
	f := strings.Split(lines[0], "|")
	if n := len([]rune(f[2])); n != 14 {
		t.Errorf("IDUB runes=%d", n)
	}
	if n := len([]rune(f[4])); n != 35 {
		t.Errorf("ubytovatel runes=%d", n)
	}
	if f[12] != "12345" {
		t.Errorf("zip=%q", f[12])
	}
	u := strings.Split(lines[1], "|")
	if n := len([]rune(u[3])); n != 50 {
		t.Errorf("surname runes=%d", n)
	}
	if n := len([]rune(u[11])); n != 30 {
		t.Errorf("doc runes=%d", n)
	}
	if n := len([]rune(u[12])); n != 15 {
		t.Errorf("visa runes=%d", n)
	}
	if u[13] != "12" {
		t.Errorf("purpose=%q", u[13])
	}
	if n := len([]rune(u[15])); n != 255 {
		t.Errorf("note runes=%d", n)
	}
}

func TestUnlDateInvalidStoredBirthLeavesFieldEmpty(t *testing.T) {
	cases := []struct {
		birth string
	}{
		{birth: ""},
		{birth: "not-a-date"},
		{birth: "1506198X"},
		{birth: "150619"},
		{birth: "150619801"},
	}
	for _, tc := range cases {
		guests := []Guest{{Surname: "X", FirstName: "Y", Nationality: "DEU", BirthDate: tc.birth}}
		out, err := BuildUNL(unlTestApartment(), Reservation{}, guests, time.Now())
		if err != nil {
			t.Fatalf("birth %q: %v", tc.birth, err)
		}
		lines := unlLines(t, out)
		if len(lines) != 2 {
			t.Fatalf("birth %q: lines %d", tc.birth, len(lines))
		}
		if got := strings.Split(lines[1], "|")[6]; got != "" {
			t.Errorf("birth %q: field 7 = %q, want empty", tc.birth, got)
		}
	}
}

func TestUnlDate(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"2026-07-01", "01.07.2026"},
		{" 2026-07-01 ", "01.07.2026"},
		{"15061980", "15.06.1980"},
		{"00002019", "00.00.2019"},
		{"", ""},
		{"not-a-date", ""},
		{"1506198X", ""},
		{"31021999", "31.02.1999"},
		{"2026-13-40", ""},
	} {
		if got := unlDate(tc.in); got != tc.want {
			t.Errorf("unlDate(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildUNLBirthDateFromStoredDDMMYYYY(t *testing.T) {
	guests := []Guest{
		{Surname: "One", FirstName: "A", Nationality: "DEU", BirthDate: "15061980"},
		{Surname: "Year", FirstName: "Only", Nationality: "DEU", BirthDate: "00002019"},
		{Surname: "Iso", FirstName: "Left", Nationality: "DEU", BirthDate: "1985-05-12"},
	}
	out, err := BuildUNL(unlTestApartment(), Reservation{}, guests, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lines := unlLines(t, out)
	if len(lines) != 4 {
		t.Fatalf("want A + 3 U, got %d", len(lines))
	}
	if got := strings.Split(lines[1], "|")[6]; got != "15.06.1980" {
		t.Errorf("DDMMYYYY birth = %q", got)
	}
	if got := strings.Split(lines[2], "|")[6]; got != "00.00.2019" {
		t.Errorf("year-only birth = %q", got)
	}
	if got := strings.Split(lines[3], "|")[6]; got != "12.05.1985" {
		t.Errorf("ISO leftover birth = %q", got)
	}
	for _, l := range lines[1:] {
		if strings.Contains(l, "15061980") || strings.Contains(l, "1985-05-12") {
			t.Errorf("raw stored birth leaked into UNL: %q", l)
		}
	}
}
