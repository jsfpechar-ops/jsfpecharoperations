package exports

import (
	"context"
	"testing"
)

// TestMaskIdentifier checks access.mask_identifier: three bullets and the
// last three characters, three bullets alone for a short value, "" for none.
func TestMaskIdentifier(t *testing.T) {
	for in, want := range map[string]string{
		"AB123456": "•••456", "abcd": "•••bcd", "abc": "•••", "a": "•••", "": "",
		"Žlutý": "•••utý",
	} {
		if got := maskIdentifier(in); got != want {
			t.Errorf("maskIdentifier(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCollectSubmissionIDs(t *testing.T) {
	guests := []row{
		{"submission_id": int64(10), "submit_state": "sent"},
		{"submission_id": int64(10), "submit_state": "sent"},
		{"submission_id": int64(20), "submit_state": "sent", "manual_filed_at": "2026-11-01"},
		{"submission_id": int64(0), "submit_state": "pending"},
		{"submission_id": int64(30), "submit_state": "queued"},
	}
	got := collectSubmissionIDs(guests)
	if len(got) != 2 || got[0] != 10 || got[1] != 30 {
		t.Fatalf("collectSubmissionIDs = %v, want [10 30]", got)
	}
	if stamps, err := loadPseudoStamps(context.Background(), nil, nil); err != nil || stamps != nil {
		t.Fatalf("loadPseudoStamps(nil) = (%v, %v), want (nil, nil)", stamps, err)
	}
}

func TestHousebookRowUsesBatchedStamps(t *testing.T) {
	d := deps{} // nil pool: must not query per row
	stamps := map[int64]string{42: "STAMP-42"}
	g := row{
		"internal_name": "Apt 1",
		"uby_idub":      "IDUB1",
		"stay_from":     "2026-11-01",
		"stay_to":       "2026-11-03",
		"surname":       "Novak",
		"first_name":    "Jan",
		"submit_state":  "sent",
		"submission_id": int64(42),
		"signature_png": "imported",
		"submitted_at":  "2026-11-01T12:00:00Z",
		"res_country":   "cz",
	}
	fields, err := housebookRow(context.Background(), d, g, stamps)
	if err != nil {
		t.Fatalf("housebookRow error: %v", err)
	}
	if fields[16] != "STAMP-42" {
		t.Fatalf("stamp = %q, want STAMP-42", fields[16])
	}
	// Manual-filed rows use manual_reference rather than stamps.
	gManual := row{
		"internal_name":    "Apt 1",
		"submit_state":     "sent",
		"submission_id":    int64(42),
		"manual_filed_at":  "2026-11-02",
		"manual_reference": "MANUAL-99",
		"signature_png":    "imported",
	}
	fields, err = housebookRow(context.Background(), d, gManual, stamps)
	if err != nil {
		t.Fatalf("housebookRow manual error: %v", err)
	}
	if fields[16] != "MANUAL-99" {
		t.Fatalf("manual stamp = %q, want MANUAL-99", fields[16])
	}
}
