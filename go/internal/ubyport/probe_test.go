package ubyport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunProbeDryRunAndLiveThreeCaseProof(t *testing.T) {
	// 1. Dry-run builds valid SOAP envelopes without network I/O.
	dryCfg := ProbeConfig{
		DryRun:       true,
		RunDuplicate: true,
		RunInvalid:   true,
		AuthCode:     "secret-auth-code",
		Password:     "secret-pass",
		UseWSA:       true,
		Now:          func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) },
	}
	dryRep, err := RunProbe(context.Background(), dryCfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !dryRep.AllPassed || len(dryRep.Cases) != 3 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	rawDry, _ := json.Marshal(dryRep)
	if strings.Contains(string(rawDry), "secret-pass") || strings.Contains(string(rawDry), "secret-auth-code") {
		t.Fatalf("probe report leaked secrets: %s", rawDry)
	}

	// 2. Full 3-case HTTP proof: accepted -> duplicate 150 -> rejected 106.
	pdfB64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 synthetic receipt"))
	var callNum int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		n := atomic.AddInt32(&callNum, 1)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		switch n {
		case 1:
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><ZapisUbytovaneResponse><ZapisUbytovaneResult><ChybyHlavicky/><ChybyZaznamu><string/></ChybyZaznamu><DokumentPotvrzeni>` + pdfB64 + `</DokumentPotvrzeni><PseudoRazitko>STAMP-2026-001</PseudoRazitko></ZapisUbytovaneResult></ZapisUbytovaneResponse></s:Body></s:Envelope>`))
		case 2:
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><ZapisUbytovaneResponse><ZapisUbytovaneResult><ChybyHlavicky/><ChybyZaznamu><string>ERR_CZE_150</string></ChybyZaznamu></ZapisUbytovaneResult></ZapisUbytovaneResponse></s:Body></s:Envelope>`))
		default:
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><ZapisUbytovaneResponse><ZapisUbytovaneResult><ChybyHlavicky/><ChybyZaznamu><string>106</string></ChybyZaznamu></ZapisUbytovaneResult></ZapisUbytovaneResponse></s:Body></s:Envelope>`))
		}
	}))
	defer srv.Close()

	liveCfg := ProbeConfig{
		Endpoint:     srv.URL,
		Username:     "testuser",
		Password:     "super-secret-password",
		AuthCode:     "super-secret-auth",
		UseNTLM:      false,
		VerifyTLS:    false,
		UseWSA:       true,
		RunDuplicate: true,
		RunInvalid:   true,
		Now:          func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) },
	}
	rep, err := RunProbe(context.Background(), liveCfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.AllPassed {
		t.Fatalf("expected all 3 A3 proof cases to pass: %+v", rep)
	}
	if rep.Cases[0].ReceiptPDFBytes == 0 || rep.Cases[0].PseudoStamp != "STAMP-2026-001" {
		t.Fatalf("case 1 missing receipt/stamp: %+v", rep.Cases[0])
	}
	if !rep.Cases[1].Duplicate150 || rep.Cases[1].T1Outcome != "already_filed_ok_duplicate" {
		t.Fatalf("case 2 failed T1 duplicate 150 classification: %+v", rep.Cases[1])
	}
	if rep.Cases[2].Classification != "error" {
		t.Fatalf("case 3 expected rejection error, got %+v", rep.Cases[2])
	}
	rawRep, _ := json.Marshal(rep)
	if strings.Contains(string(rawRep), "super-secret") {
		t.Fatalf("live report leaked credentials: %s", rawRep)
	}
}
