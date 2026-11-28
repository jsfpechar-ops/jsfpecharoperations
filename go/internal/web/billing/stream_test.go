package billingweb

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStartZipOmitsContentLength(t *testing.T) {
	rec := httptest.NewRecorder()
	startZip(rec, "ubyhost-billing-all.zip")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Errorf("Content-Length = %q, want empty", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/zip" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="ubyhost-billing-all.zip"` {
		t.Errorf("Content-Disposition = %q", got)
	}
}

func TestWriteAllCSVZipStreaming(t *testing.T) {
	tables := []exportCSVTable{
		{
			Name:   "zakaznici.csv",
			Header: []string{"Uzivatel", "Email"},
			Rows:   [][]string{{"Alfa; s.r.o.", "alfa@example.test"}},
		},
		{
			Name:   "faktury.csv",
			Header: []string{"Cislo"},
			Rows:   [][]string{{"UBY-2026-0001"}},
		},
		{
			Name:   "platby.csv",
			Header: []string{"Nadpis"},
			Rows:   [][]string{{"seed-001"}},
		},
	}
	var buf bytes.Buffer
	if err := writeAllCSVZip(&buf, tables); err != nil {
		t.Fatalf("writeAllCSVZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("entries = %d, want 3", len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	var entry bytes.Buffer
	if _, err := entry.ReadFrom(rc); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	got := entry.String()
	if !strings.HasPrefix(got, bom) {
		t.Errorf("missing BOM in %q", got)
	}
	if !strings.Contains(got, `"Alfa; s.r.o.";alfa@example.test`) {
		t.Errorf("unexpected csv content: %q", got)
	}
}
