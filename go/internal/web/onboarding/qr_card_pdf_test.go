package onboarding

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRenderQRCardPDF(t *testing.T) {
	pdfBytes, err := RenderQRCardPDF(QRCardData{
		ApartmentName: "Apartmán Vinohrady · Žižkov",
		GuestURL:      "https://ubyhost.cz/l/apartman-vinohrady-abc123",
		PIN:           "482910",
		OperatorName:  "Ubytování Novák s.r.o.",
	})
	if err != nil {
		t.Fatalf("RenderQRCardPDF: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("missing PDF header: %q", pdfBytes[:min(16, len(pdfBytes))])
	}
	if !bytes.Contains(pdfBytes, []byte("%%EOF")) {
		t.Fatal("missing PDF EOF trailer")
	}
	if len(pdfBytes) < 4000 {
		t.Fatalf("unexpectedly small PDF: %d bytes", len(pdfBytes))
	}

	// Also verify without PIN.
	noPin, err := RenderQRCardPDF(QRCardData{
		ApartmentName: "Studio Karlín",
		GuestURL:      "https://ubyhost.cz/l/studio-karlin-xyz789",
	})
	if err != nil {
		t.Fatalf("RenderQRCardPDF without PIN: %v", err)
	}
	if !bytes.HasPrefix(noPin, []byte("%PDF-")) {
		t.Fatal("no-PIN output is not a valid PDF")
	}
}

func TestQRCardPDFHandlerAuthAndScoping(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	env := func(k string) string {
		switch k {
		case "UBYHOST_SECRET_KEY":
			return "test-qr-card-secret-key-32-bytes!!"
		case "UBYHOST_PUBLIC_BASE_URL":
			return "https://ubyhost.example"
		}
		return ""
	}
	mustExec(t, pool, `INSERT INTO user_account (id, username, password_hash, email, role, active, session_version, created_at) VALUES
		(7101, 'qrhost1', 'x', 'host1@example.com', 'host', 1, 1, '2026-01-01T00:00:00+00:00'),
		(7102, 'qrhost2', 'x', 'host2@example.com', 'host', 1, 1, '2026-01-01T00:00:00+00:00')`)
	seedLegalAcceptance(t, pool, 7101, 7102)
	mustExec(t, pool, `INSERT INTO legal_entity (id, owner_user_id, name, ico, seat, contact_email, created_at) VALUES
		(7201, 7101, 'Novák s.r.o.', '12345679', 'Praha 2', 'host1@example.com', '2026-01-01T00:00:00+00:00')`)
	mustExec(t, pool, `INSERT INTO apartment (id, owner_user_id, legal_entity_id, internal_name, permalink_token, permalink_pin, created_at) VALUES
		(7301, 7101, 7201, 'Apartmán Žižkov', 'tok-7301-secret', '123456', '2026-01-01T00:00:00+00:00'),
		(7302, 7102, NULL, 'Cizí byt', 'tok-7302-secret', '654321', '2026-01-01T00:00:00+00:00')`)
	_ = ctx

	mux := http.NewServeMux()
	mux.Handle("GET /apartments/{id}/qr-card.pdf", QRCardPDFHandler(pool, env, func() time.Time { return now }))

	// Unauthenticated -> redirect to /login.
	unauth := httptest.NewRecorder()
	mux.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/apartments/7301/qr-card.pdf", nil))
	if unauth.Code != http.StatusSeeOther || !strings.HasPrefix(unauth.Header().Get("Location"), "/login") {
		t.Fatalf("unauthenticated: status %d loc %q", unauth.Code, unauth.Header().Get("Location"))
	}

	// Owner -> 200 valid PDF with attachment disposition.
	req := httptest.NewRequest(http.MethodGet, "/apartments/7301/qr-card.pdf", nil)
	addHostCookie(t, req, env, 7101, 1, now)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner: status %d body %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("Content-Type %q, want application/pdf", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="qr-checkin-7301.pdf"` {
		t.Errorf("Content-Disposition %q", cd)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatal("response body is not a PDF")
	}

	// Another host's apartment -> 404.
	reqOther := httptest.NewRequest(http.MethodGet, "/apartments/7302/qr-card.pdf", nil)
	addHostCookie(t, reqOther, env, 7101, 1, now)
	recOther := httptest.NewRecorder()
	mux.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusNotFound {
		t.Fatalf("other workspace apartment: status %d, want 404", recOther.Code)
	}

	// Unknown apartment -> 404.
	reqMissing := httptest.NewRequest(http.MethodGet, "/apartments/999999/qr-card.pdf", nil)
	addHostCookie(t, reqMissing, env, 7101, 1, now)
	recMissing := httptest.NewRecorder()
	mux.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing apartment: status %d, want 404", recMissing.Code)
	}
}
