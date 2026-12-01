package ubyport

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ProbeConfig holds connection and facility metadata for the A3 real UbyPort v2
// test-service proof (`ubyhost-web ubyport-probe`). Credentials are never
// serialized into ProbeReport.
type ProbeConfig struct {
	Endpoint  string
	Username  string
	Password  string
	Domain    string
	AuthCode  string
	UseNTLM   bool
	VerifyTLS bool
	UseWSA    bool
	DryRun    bool

	Apartment Apartment

	RunDuplicate bool
	RunInvalid   bool
	Now          func() time.Time
}

// ProbeConfigFromEnv reads UBYPORT_PROBE_* CLI environment variables.
func ProbeConfigFromEnv(getenv func(string) string) ProbeConfig {
	truthy := func(v string, def bool) bool {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "":
			return def
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	}
	return ProbeConfig{
		Endpoint:  strings.TrimSpace(getenv("UBYPORT_PROBE_ENDPOINT")),
		Username:  strings.TrimSpace(getenv("UBYPORT_PROBE_USER")),
		Password:  getenv("UBYPORT_PROBE_PASSWORD"),
		Domain:    strings.TrimSpace(getenv("UBYPORT_PROBE_DOMAIN")),
		AuthCode:  strings.TrimSpace(getenv("UBYPORT_PROBE_AUTH_CODE")),
		UseNTLM:   truthy(getenv("UBYPORT_PROBE_NTLM"), true),
		VerifyTLS: truthy(getenv("UBYPORT_PROBE_VERIFY_TLS"), true),
		UseWSA:    truthy(getenv("UBYPORT_PROBE_WSA"), true),
		Apartment: Apartment{
			UbyIdub:      strings.TrimSpace(getenv("UBYPORT_PROBE_IDUB")),
			UbyMark:      strings.TrimSpace(getenv("UBYPORT_PROBE_MARK")),
			UbyName:      strings.TrimSpace(getenv("UBYPORT_PROBE_NAME")),
			UbyContact:   strings.TrimSpace(getenv("UBYPORT_PROBE_CONTACT")),
			AddrOkres:    strings.TrimSpace(getenv("UBYPORT_PROBE_OKRES")),
			AddrObec:     strings.TrimSpace(getenv("UBYPORT_PROBE_OBEC")),
			AddrStreet:   strings.TrimSpace(getenv("UBYPORT_PROBE_STREET")),
			AddrHouseNo:  strings.TrimSpace(getenv("UBYPORT_PROBE_HOUSE_NO")),
			AddrOrientNo: strings.TrimSpace(getenv("UBYPORT_PROBE_ORIENT_NO")),
			AddrZip:      strings.TrimSpace(getenv("UBYPORT_PROBE_ZIP")),
		},
	}
}

// ProbeCaseResult captures the sanitized outcome of one A3 test-service step.
type ProbeCaseResult struct {
	Case            string   `json:"case"`
	OK              bool     `json:"ok"`
	DryRun          bool     `json:"dry_run,omitempty"`
	Classification  string   `json:"classification"`
	Duplicate150    bool     `json:"duplicate_150,omitempty"`
	T1Outcome       string   `json:"t1_outcome,omitempty"`
	PseudoStamp     string   `json:"pseudo_stamp,omitempty"`
	ReceiptPDFBytes int      `json:"receipt_pdf_bytes,omitempty"`
	HeaderErrors    string   `json:"header_errors,omitempty"`
	RecordErrors    []string `json:"record_errors,omitempty"`
	Messages        []string `json:"messages,omitempty"`
	ResponseTags    []string `json:"response_tags,omitempty"`
	Fault           string   `json:"fault,omitempty"`
	TransportError  string   `json:"transport_error,omitempty"`
	DurationMS      int64    `json:"duration_ms"`
}

// ProbeReport summarizes an A3 proof run with zero credentials or real guest PII.
type ProbeReport struct {
	CheckedAtUTC string            `json:"checked_at_utc"`
	Endpoint     string            `json:"endpoint"`
	UseNTLM      bool              `json:"use_ntlm"`
	VerifyTLS    bool              `json:"verify_tls"`
	UseWSA       bool              `json:"use_wsa"`
	DryRun       bool              `json:"dry_run"`
	FacilityIDUB string            `json:"facility_idub"`
	AllPassed    bool              `json:"all_passed"`
	Cases        []ProbeCaseResult `json:"cases"`
}

// RunProbe executes the A3 UbyPort v2 test-service verification sequence:
//  1. accepted: valid synthetic guest record, verifies receipt PDF & stamp
//  2. duplicate_150 (optional): resends the exact synthetic record to prove T1 code 150
//  3. rejected (optional): sends an invalid synthetic record to prove rejection parsing
func RunProbe(ctx context.Context, cfg ProbeConfig, client *Client) (ProbeReport, error) {
	now := time.Now().UTC()
	if cfg.Now != nil {
		now = cfg.Now().UTC()
	}
	if !cfg.DryRun && strings.TrimSpace(cfg.Endpoint) == "" {
		return ProbeReport{}, errors.New("ubyport probe: UBYPORT_PROBE_ENDPOINT is required (or pass --dry-run)")
	}
	if strings.TrimSpace(cfg.Apartment.UbyIdub) == "" {
		cfg.Apartment.UbyIdub = "000000"
	}
	if strings.TrimSpace(cfg.Apartment.UbyMark) == "" {
		cfg.Apartment.UbyMark = "TST"
	}
	if strings.TrimSpace(cfg.Apartment.UbyName) == "" {
		cfg.Apartment.UbyName = "UBYHOST PROBE TEST"
	}
	if strings.TrimSpace(cfg.Apartment.AddrObec) == "" {
		cfg.Apartment.AddrObec = "Praha"
	}
	if strings.TrimSpace(cfg.Apartment.AddrZip) == "" {
		cfg.Apartment.AddrZip = "11000"
	}
	if client == nil && !cfg.DryRun {
		client = NewClient(cfg.Endpoint, cfg.Username, cfg.Password, cfg.Domain, cfg.AuthCode, cfg.UseNTLM, cfg.VerifyTLS)
	}

	arrival := now.Format("2006-01-02")
	departure := now.AddDate(0, 0, 2).Format("2006-01-02")
	syntheticDoc := fmt.Sprintf("T%08d", now.Unix()%100000000)

	validGuest := Guest{
		StayFrom:    arrival,
		StayTo:      departure,
		Surname:     "MUSTERMANN",
		FirstName:   "ERIKA",
		BirthDate:   "1990-05-15",
		Nationality: "DEU",
		DocNumber:   syntheticDoc,
		ResStreet:   "Teststrasse 1",
		ResCity:     "Berlin",
		ResCountry:  "DEU",
		Purpose:     "10",
		Note:        "UBYHOST-A3-PROBE",
	}
	invalidGuest := validGuest
	invalidGuest.Nationality = "ZZZ"
	invalidGuest.DocNumber = ""

	resDates := Reservation{DateFrom: arrival, DateTo: departure}
	header := Header(cfg.Apartment)

	report := ProbeReport{
		CheckedAtUTC: now.Format(time.RFC3339),
		Endpoint:     cfg.Endpoint,
		UseNTLM:      cfg.UseNTLM,
		VerifyTLS:    cfg.VerifyTLS,
		UseWSA:       cfg.UseWSA,
		DryRun:       cfg.DryRun,
		FacilityIDUB: cfg.Apartment.UbyIdub,
		AllPassed:    true,
	}

	runCase := func(name string, g Guest, expect string) ProbeCaseResult {
		start := time.Now()
		env := BuildZapisUbytovane(header, []map[string]any{GuestFields(g, resDates)}, cfg.AuthCode, cfg.UseWSA)
		res := ProbeCaseResult{Case: name, DryRun: cfg.DryRun}
		if cfg.DryRun {
			res.OK = strings.Contains(env, "<ZapisUbytovane ") && strings.Contains(env, "<d:VracetPDF>true</d:VracetPDF>")
			res.Classification = "dry_run_envelope_valid"
			res.DurationMS = time.Since(start).Milliseconds()
			return res
		}
		raw, err := client.Post(ctx, "ZapisUbytovane", env)
		res.DurationMS = time.Since(start).Milliseconds()
		if err != nil {
			res.TransportError = sanitizeProbeError(err.Error(), cfg.Password, cfg.AuthCode)
			res.Classification = "transport_error"
			return res
		}
		rawBytes := []byte(raw)
		if fault := ParseFault(rawBytes); fault != nil {
			res.Fault = CleanFaultText(*fault)
			res.Classification = "soap_fault"
			return res
		}
		res.ResponseTags = ResponseElementNames(rawBytes)
		parsed, perr := ParseZapisResponse(rawBytes)
		if perr != nil {
			res.TransportError = perr.Error()
			res.Classification = "parse_error"
			return res
		}
		res.HeaderErrors = parsed.HeaderErrors
		res.RecordErrors = parsed.RecordErrors
		res.PseudoStamp = parsed.PseudoStamp
		if parsed.ReceiptPDF != "" {
			if dec, derr := base64.StdEncoding.DecodeString(parsed.ReceiptPDF); derr == nil {
				res.ReceiptPDFBytes = len(dec)
			}
		}

		var hdrPtr, recPtr *string
		if parsed.HeaderErrors != "" {
			hdrPtr = &parsed.HeaderErrors
		}
		if len(parsed.RecordErrors) > 0 {
			recPtr = &parsed.RecordErrors[0]
		}
		state, msgs := Classify(hdrPtr, recPtr, nil, "en", nil)
		res.Classification = state
		res.Messages = msgs
		res.Duplicate150 = RecordIsDuplicate(recPtr, nil)

		switch expect {
		case "accepted":
			res.OK = state == "accepted" && (res.ReceiptPDFBytes > 0 || res.PseudoStamp != "")
		case "duplicate_150":
			if res.Duplicate150 {
				res.T1Outcome = "already_filed_ok_duplicate"
				res.OK = true
			} else {
				res.T1Outcome = "unexpected_non_duplicate"
			}
		case "rejected":
			res.OK = state == "error" || state == "not_correctable"
		}
		return res
	}

	c1 := runCase("accepted", validGuest, "accepted")
	report.Cases = append(report.Cases, c1)
	if !c1.OK {
		report.AllPassed = false
	}
	if cfg.RunDuplicate {
		c2 := runCase("duplicate_150", validGuest, "duplicate_150")
		report.Cases = append(report.Cases, c2)
		if !c2.OK {
			report.AllPassed = false
		}
	}
	if cfg.RunInvalid {
		c3 := runCase("rejected", invalidGuest, "rejected")
		report.Cases = append(report.Cases, c3)
		if !c3.OK {
			report.AllPassed = false
		}
	}
	return report, nil
}

func sanitizeProbeError(msg, password, authCode string) string {
	out := msg
	if password != "" {
		out = strings.ReplaceAll(out, password, "[REDACTED]")
	}
	if authCode != "" {
		out = strings.ReplaceAll(out, authCode, "[REDACTED]")
	}
	return out
}
