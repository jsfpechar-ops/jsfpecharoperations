package submissions

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

func TestDecryptDocNumber(t *testing.T) {
	key := base64.URLEncoding.EncodeToString(make([]byte, 32))
	getenv := func(k string) string {
		if k == "UBYHOST_DATA_KEYS" {
			return key
		}
		if k == "UBYHOST_DATA_KEY_LEGACY" {
			return "0"
		}
		return testGetenv(k)
	}
	mf, err := secure.LoadDataKeys(getenv)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := mf.EncryptField("ENC987654")
	if err != nil {
		t.Fatal(err)
	}
	var cached *secure.MultiFernet
	got, err := decryptDocNumber(getenv, &cached, "", enc)
	if err != nil {
		t.Fatalf("decryptDocNumber(enc): %v", err)
	}
	if got != "ENC987654" {
		t.Fatalf("got %q, want ENC987654", got)
	}
	// Plaintext fallback when enc is empty.
	gotPlain, err := decryptDocNumber(getenv, &cached, "PLAIN123", "")
	if err != nil {
		t.Fatalf("decryptDocNumber(plain): %v", err)
	}
	if gotPlain != "PLAIN123" {
		t.Fatalf("got %q, want PLAIN123", gotPlain)
	}
}

func TestParseRecordErrorsSkipsNull(t *testing.T) {
	display, entries := parseRecordErrors(`[null, "real error"]`)
	if len(display) != 1 || display[0] != "real error" {
		t.Fatalf("display = %#v, want [\"real error\"]", display)
	}
	if len(entries) != 2 || entries[0] != "" || entries[1] != "real error" {
		t.Fatalf("entries = %#v, want [\"\" \"real error\"]", entries)
	}
	for _, s := range display {
		if strings.Contains(s, "<nil>") {
			t.Fatalf("display contains <nil>: %#v", display)
		}
	}
}

func TestSubmissionDetailTemplateRendersDereferencedIDsAndNoNil(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	receiptID := int64(42)
	fixResID := int64(99)
	display, _ := parseRecordErrors(`[null, "real error"]`)
	data := detailPage{
		DetailPage: DetailPage{
			Submission: SubmissionDetail{
				ID:          7,
				ApartmentID: 3,
				State:       "failed",
			},
			Guests: []GuestDetail{
				{
					ID:                  11,
					ReservationID:       99,
					FirstName:           "Jan",
					Surname:             "Novak",
					Nationality:         "DEU",
					DocNumber:           "ENC987654",
					ReceiptSubmissionID: &receiptID,
					Result:              "duplicate",
					Index:               1,
					DocVisible:          true,
				},
			},
			RecordErrors:   display,
			FixReservation: &fixResID,
		},
		Lang: "en",
	}
	req := httptest.NewRequest(http.MethodGet, "/submissions/7?lang=en", nil)
	rec := httptest.NewRecorder()
	page := layout.Page{
		Title:    detailTitle("en", 7),
		Nav:      "submissions",
		BodyKind: "detail",
		V2:       true,
	}
	if err := layout.RenderPinnedCSRF(rec, req, layout.Env{Getenv: testGetenv, Now: now}, nil, page, pages, "submission_detail", data); err != nil {
		t.Fatalf("RenderPinnedCSRF: %v", err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="/submissions/42"`) {
		t.Fatalf("expected href=/submissions/42 in rendered HTML")
	}
	if !strings.Contains(body, "Report #42") {
		t.Fatalf("expected Report #42 in rendered HTML, body snippet missing it")
	}
	if strings.Contains(body, "Report #0x") || strings.Contains(body, "/submissions/0x") {
		t.Fatalf("rendered HTML leaked pointer address")
	}
	if !strings.Contains(body, `href="/reservations/99#guests"`) {
		t.Fatalf("expected href=/reservations/99#guests in rendered HTML")
	}
	if !strings.Contains(body, "real error") {
		t.Fatalf("expected real error in rendered HTML")
	}
	if strings.Contains(body, "&lt;nil&gt;") || strings.Contains(body, "<nil>") {
		t.Fatalf("rendered HTML contains <nil>")
	}
}

func TestLoadDetailEncryptedDocNumberAndNullRecordErrors(t *testing.T) {
	pool := dbPool(t)
	ctx := t.Context()
	stamp := "2026-11-01T10:00:00+00:00"
	key := base64.URLEncoding.EncodeToString(make([]byte, 32))
	getenv := func(k string) string {
		if k == "UBYHOST_DATA_KEYS" {
			return key
		}
		if k == "UBYHOST_DATA_KEY_LEGACY" {
			return "0"
		}
		return testGetenv(k)
	}
	mf, err := secure.LoadDataKeys(getenv)
	if err != nil {
		t.Fatal(err)
	}
	encDoc, err := mf.EncryptField("ENC-DOC-123")
	if err != nil {
		t.Fatal(err)
	}

	var ownerID, aptID, resID, receiptSubID, guestID, subID int64
	if err := pool.QueryRow(ctx, `INSERT INTO user_account (username, password_hash, role, active, session_version, created_at, email)
		VALUES ('enc-sub', 'x', 'host', 1, 1, $1, 'enc-sub@example.test') RETURNING id`, stamp).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO apartment (owner_user_id, internal_name, permalink_token, active, created_at)
		VALUES ($1, 'Enc Flat', 'tokencsub', 1, $2) RETURNING id`, ownerID, stamp).Scan(&aptID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reservation (apartment_id, uid, date_from, date_to, status, source, created_at, updated_at)
		VALUES ($1, 'uid-enc-sub', '2026-11-01', '2026-11-03', 'active', 'manual', $2, $2) RETURNING id`, aptID, stamp).Scan(&resID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO submission (apartment_id, created_at, mode, guest_ids, state)
		VALUES ($1, $2, 'manual', '[]', 'accepted') RETURNING id`, aptID, stamp).Scan(&receiptSubID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO guest (reservation_id, first_name, surname, nationality, doc_number, doc_number_enc, receipt_submission_id, is_lead, entered_by, created_at, updated_at)
		VALUES ($1, 'Enc', 'Guest', 'DEU', NULL, $2, $3, 1, 'host', $4, $4) RETURNING id`, resID, encDoc, receiptSubID, stamp).Scan(&guestID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO submission (apartment_id, created_at, mode, guest_ids, state, record_errors)
		VALUES ($1, $2, 'manual', $3, 'error', '[null, "real error"]') RETURNING id`,
		aptID, stamp, fmt.Sprintf("[%d]", guestID)).Scan(&subID); err != nil {
		t.Fatal(err)
	}

	page, ok, err := LoadDetail(ctx, pool, getenv, ownerID, subID, "en")
	if err != nil {
		t.Fatalf("LoadDetail: %v", err)
	}
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if len(page.Guests) != 1 {
		t.Fatalf("guests = %d, want 1", len(page.Guests))
	}
	if page.Guests[0].DocNumber != "ENC-DOC-123" {
		t.Fatalf("DocNumber = %q, want ENC-DOC-123", page.Guests[0].DocNumber)
	}
	if page.Guests[0].ReceiptSubmissionID == nil || *page.Guests[0].ReceiptSubmissionID != receiptSubID {
		t.Fatalf("ReceiptSubmissionID = %v, want %d", page.Guests[0].ReceiptSubmissionID, receiptSubID)
	}
	if len(page.RecordErrors) != 1 || page.RecordErrors[0] != "real error" {
		t.Fatalf("RecordErrors = %#v, want [\"real error\"]", page.RecordErrors)
	}
}
