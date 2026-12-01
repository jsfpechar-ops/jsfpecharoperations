package exports

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStartAttachmentOmitsContentLength(t *testing.T) {
	rec := httptest.NewRecorder()
	startAttachment(rec, "text/csv; charset=utf-8", "test.csv")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Errorf("Content-Length = %q, want empty for chunked streaming", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="test.csv"` {
		t.Errorf("Content-Disposition = %q", got)
	}
}

func TestWriteArchivedHousebookCSVStreaming(t *testing.T) {
	var buf bytes.Buffer
	rows := []row{
		{
			"internal_name": "Apt =1",
			"stay_from":     "2026-11-01",
			"stay_to":       "2026-11-03",
			"surname":       "Novák",
			"first_name":    "Jan;Jr",
		},
	}
	if err := writeArchivedHousebookCSV(&buf, rows); err != nil {
		t.Fatalf("writeArchivedHousebookCSV: %v", err)
	}
	got := buf.String()
	if !strings.HasPrefix(got, bom) {
		t.Errorf("missing UTF-8 BOM")
	}
	if !strings.Contains(got, "'Apt =1") && !strings.Contains(got, "Apt =1") {
		t.Errorf("unexpected output: %q", got)
	}
	if !strings.Contains(got, `"Jan;Jr"`) {
		t.Errorf("semicolon field not quoted: %q", got)
	}
	if !strings.HasSuffix(got, "\r\n") {
		t.Errorf("missing CRLF line ending")
	}
}

func TestWriteReceiptsZipStreaming(t *testing.T) {
	pdf1 := "%PDF-1.4\nfirst"
	pdf2 := "%PDF-1.4\nsecond"
	b64_1 := base64.StdEncoding.EncodeToString([]byte(pdf1))
	b64_2 := base64.StdEncoding.EncodeToString([]byte(pdf2))
	empty := ""
	bad := "not-valid-base64!!!"

	list := []receiptRow{
		{id: 1, createdAt: "2026-11-01T10:00:00Z", receiptPDF: &b64_1},
		{id: 2, createdAt: "2026-11-02T10:00:00Z", receiptPDF: &empty},
		{id: 3, createdAt: "2026-11-03T10:00:00Z", receiptPDF: &bad},
		{id: 4, createdAt: "2026-11-04T10:00:00Z", receiptPDF: &b64_2},
	}
	if !hasDecodableReceipt(list) {
		t.Fatal("hasDecodableReceipt = false, want true")
	}
	if hasDecodableReceipt(list[1:3]) {
		t.Fatal("hasDecodableReceipt = true for empty/bad, want false")
	}

	var buf bytes.Buffer
	at := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	if err := writeReceiptsZip(&buf, list, stayReceiptName, at); err != nil {
		t.Fatalf("writeReceiptsZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("zip entries = %d, want 2", len(zr.File))
	}
	if zr.File[0].Name != "dorucenka-1-2026-11-01.pdf" || zr.File[1].Name != "dorucenka-4-2026-11-04.pdf" {
		t.Errorf("names = %q, %q", zr.File[0].Name, zr.File[1].Name)
	}
}

func TestStreamedExportHandlersAuthBeforeStreaming(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC) }
	getenv := func(k string) string {
		if k == "UBYHOST_SECRET_KEY" {
			return "0123456789abcdef0123456789abcdef"
		}
		return ""
	}
	cases := []struct {
		name    string
		method  string
		path    string
		handler http.HandlerFunc
		want    int
	}{
		{"reservations_head", http.MethodHead, "/reservations.csv", ReservationsCSVHandler(nil, getenv, now), http.StatusMethodNotAllowed},
		{"reservations_unauth", http.MethodGet, "/reservations.csv", ReservationsCSVHandler(nil, getenv, now), http.StatusSeeOther},
		{"housebook_unauth", http.MethodGet, "/housebook.csv", HousebookCSVHandler(nil, getenv, now), http.StatusSeeOther},
		{"housebook_zip_unauth", http.MethodGet, "/housebook/pdfs.zip", HousebookPDFsHandler(nil, getenv, now), http.StatusSeeOther},
		{"receipts_zip_unauth", http.MethodGet, "/submissions/receipts.zip", ReceiptsZipHandler(nil, getenv, now), http.StatusSeeOther},
		{"workspace_get", http.MethodGet, "/settings/workspace-export", WorkspaceExportHandler(nil, getenv, now), http.StatusMethodNotAllowed},
		{"workspace_csrf", http.MethodPost, "/settings/workspace-export", WorkspaceExportHandler(nil, getenv, now), http.StatusSeeOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			tc.handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store, private" {
				t.Errorf("Cache-Control = %q, want no-store, private", got)
			}
			if got := rec.Header().Get("Content-Disposition"); got != "" {
				t.Errorf("Content-Disposition = %q, want empty on error/redirect", got)
			}
		})
	}
}

func TestWriteWorkspaceExportToWriterAndFile(t *testing.T) {
	w, _ := newRoutesWorld(t)
	ctx := t.Context()

	var memBuf bytes.Buffer
	if err := WriteWorkspaceExport(ctx, w.pool, w.getenv, 1, w.at, &memBuf); err != nil {
		t.Fatalf("WriteWorkspaceExport(bytes.Buffer): %v", err)
	}
	f, err := os.CreateTemp(t.TempDir(), "ws-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteWorkspaceExport(ctx, w.pool, w.getenv, 1, w.at, f); err != nil {
		t.Fatalf("WriteWorkspaceExport(*os.File): %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	diskBytes, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(memBuf.Bytes(), diskBytes) {
		t.Errorf("WriteWorkspaceExport output differs between bytes.Buffer (%d bytes) and *os.File (%d bytes)",
			memBuf.Len(), len(diskBytes))
	}
}
