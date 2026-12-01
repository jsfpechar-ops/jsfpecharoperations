package validation

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

// golden.json is written by App/scripts/validation_golden.py from the Python
// functions with the clock pinned to 2026-11-01.
//
//go:embed testdata/golden.json
var goldenJSON []byte

type goldenGuest struct {
	Name     string            `json:"name"`
	Guest    map[string]string `json:"guest"`
	DateFrom string            `json:"date_from"`
	DateTo   string            `json:"date_to"`
	Raw      map[string]string `json:"raw"`
	Issues   [][3]string       `json:"issues"`
	Complete bool              `json:"complete"`
}

type goldenApartment struct {
	Name   string            `json:"name"`
	Row    map[string]string `json:"row"`
	Issues [][3]string       `json:"issues"`
}

type golden struct {
	Today     string            `json:"today"`
	Guest     []goldenGuest     `json:"guest"`
	Apartment []goldenApartment `json:"apartment"`
}

func compareIssues(t *testing.T, got []Issue, want [][3]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d issues, want %d\ngot:  %+v\nwant: %q", len(got), len(want), got, want)
	}
	for i, w := range want {
		if got[i].Field != w[0] || got[i].Message != w[1] || got[i].Severity != w[2] {
			t.Errorf("issue %d:\ngot:  %q %q %q\nwant: %q %q %q",
				i, got[i].Field, got[i].Message, got[i].Severity, w[0], w[1], w[2])
		}
	}
}

func TestGuestGolden(t *testing.T) {
	var gd golden
	if err := json.Unmarshal(goldenJSON, &gd); err != nil {
		t.Fatal(err)
	}
	today, err := time.Parse("2006-01-02", gd.Today)
	if err != nil {
		t.Fatal(err)
	}
	if len(gd.Guest) < 80 {
		t.Fatalf("golden has %d guest cases, want at least 80", len(gd.Guest))
	}
	for _, c := range gd.Guest {
		t.Run(c.Name, func(t *testing.T) {
			m := c.Guest
			row := GuestRow{
				Surname: m["surname"], FirstName: m["first_name"], BirthDate: m["birth_date"],
				Nationality: m["nationality"], DocNumber: m["doc_number"], VisaNumber: m["visa_number"],
				ResStreet: m["res_street"], ResCity: m["res_city"], ResCountry: m["res_country"],
				Purpose: m["purpose"], Note: m["note"], StayFrom: m["stay_from"],
				StayTo: m["stay_to"], SignaturePNG: m["signature_png"],
			}
			if c.Raw != nil {
				from, to := stayDates(row, c.DateFrom, c.DateTo)
				got := validateGuest(row, from, to, today, c.Raw)
				compareIssues(t, got, c.Issues)
				if complete := len(ErrorsOnly(got)) == 0; complete != c.Complete {
					t.Errorf("complete: got %v, want %v", complete, c.Complete)
				}
				return
			}
			compareIssues(t, GuestIssues(row, c.DateFrom, c.DateTo, today), c.Issues)
			if complete := GuestIsComplete(row, c.DateFrom, c.DateTo, today); complete != c.Complete {
				t.Errorf("complete: got %v, want %v", complete, c.Complete)
			}
		})
	}
}

func TestApartmentGolden(t *testing.T) {
	var gd golden
	if err := json.Unmarshal(goldenJSON, &gd); err != nil {
		t.Fatal(err)
	}
	if len(gd.Apartment) < 25 {
		t.Fatalf("golden has %d apartment cases, want at least 25", len(gd.Apartment))
	}
	for _, c := range gd.Apartment {
		t.Run(c.Name, func(t *testing.T) {
			compareIssues(t, ValidateApartment(c.Row), c.Issues)
		})
	}
}

func makeSignatureDataURL(tb testing.TB, width, height int) string {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			// Non-uniform pattern so PNG compression produces a realistic ~16KB+ payload.
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*31 + y*17) ^ (x >> 2)),
				G: uint8((x*13 + y*29) ^ (y >> 1)),
				B: uint8((x*7 + y*41) & 0xff),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		tb.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestParseSignatureDataURLEdgeCases(t *testing.T) {
	validPNG := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAAAAACMmsGiAAAAC0lEQVR42mNgwAQAABQAAe5aaQkAAAAASUVORK5CYII="
	validPNGPayload := strings.TrimPrefix(validPNG, "data:image/png;base64,")

	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	validJPEG := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegBuf.Bytes())

	// Valid cases.
	for _, tc := range []struct {
		name string
		in   string
		want []byte
	}{
		{"png", validPNG, nil},
		{"png_outer_whitespace", " \t\n\x1f" + validPNG + "\r\n ", nil},
		{"jpeg", validJPEG, jpegBuf.Bytes()},
		{"large_16kb_png", makeSignatureDataURL(t, 120, 80), nil},
	} {
		t.Run("ok_"+tc.name, func(t *testing.T) {
			got, err := parseSignatureDataURL(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) == 0 {
				t.Fatal("empty decoded image")
			}
			if tc.want != nil && !bytes.Equal(got, tc.want) {
				t.Fatal("decoded bytes differ")
			}
		})
	}

	// Invalid cases: must all return error("signature").
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"empty_payload_png", "data:image/png;base64,"},
		{"empty_payload_jpeg", "data:image/jpeg;base64,"},
		{"embedded_lf", "data:image/png;base64," + validPNGPayload[:12] + "\n" + validPNGPayload[12:]},
		{"embedded_cr", "data:image/png;base64," + validPNGPayload[:12] + "\r" + validPNGPayload[12:]},
		{"embedded_crlf", "data:image/png;base64," + validPNGPayload[:12] + "\r\n" + validPNGPayload[12:]},
		{"embedded_space", "data:image/png;base64," + validPNGPayload[:12] + " " + validPNGPayload[12:]},
		{"embedded_tab", "data:image/png;base64," + validPNGPayload[:12] + "\t" + validPNGPayload[12:]},
		{"uppercase_data", "DATA:image/png;base64," + validPNGPayload},
		{"uppercase_mime", "data:image/PNG;base64," + validPNGPayload},
		{"uppercase_base64", "data:image/png;BASE64," + validPNGPayload},
		{"webp_mime", "data:image/webp;base64," + validPNGPayload},
		{"gif_mime", "data:image/gif;base64,R0lGODlh"},
		{"non_ascii_payload", "data:image/png;base64,é" + validPNGPayload},
		{"urlsafe_chars", "data:image/png;base64,iVBORw0KGgo-_w=="},
		{"png_bytes_as_jpeg", "data:image/jpeg;base64," + validPNGPayload},
		{"jpeg_bytes_as_png", "data:image/png;base64," + strings.TrimPrefix(validJPEG, "data:image/jpeg;base64,")},
		{"over_payload_cap", "data:image/png;base64," + strings.Repeat("A", maxSignaturePayloadChars+1)},
		{"truncated_png", "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAQ="},
	} {
		t.Run("err_"+tc.name, func(t *testing.T) {
			if _, err := parseSignatureDataURL(tc.in); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			} else if err.Error() != "signature" {
				t.Fatalf("got error %q, want %q", err.Error(), "signature")
			}
		})
	}
}

func BenchmarkParseSignatureDataURL16KB(b *testing.B) {
	sig := makeSignatureDataURL(b, 120, 80)
	if len(sig) < 16*1024 {
		b.Fatalf("expected >=16KB signature fixture, got %d bytes", len(sig))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := parseSignatureDataURL(sig); err != nil {
			b.Fatal(err)
		}
	}
}
