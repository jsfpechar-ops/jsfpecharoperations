package stayfees

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestPDFsZipCorruptEntryReturns500(t *testing.T) {
	e := newDownloadEnv(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE stay_fee_filing SET pdf_enc = $1 WHERE id = 9`, []byte("corrupt-token")); err != nil {
		t.Fatal(err)
	}
	rec := e.get("host1", "/stay-fees/pdfs.zip?month=2026-10")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("corrupt mid-zip entry: status %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Header().Get("Content-Type"), "application/zip") {
		t.Errorf("must not send application/zip header on 500")
	}
}

func TestSafeFilenamePart(t *testing.T) {
	if got := safeFilenamePart("12/34\"..\r\n", "fallback"); got != "1234.." {
		t.Fatalf("got %q", got)
	}
	if got := safeFilenamePart("///", "fallback"); got != "fallback" {
		t.Fatalf("got %q", got)
	}
}
