package mcp

import (
	"fmt"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/validation"
)

// DeadlineCalcResult is returned by the public Czech UbyPort deadline calculator tool.
type DeadlineCalcResult struct {
	ArrivalDate       string  `json:"arrival_date"`
	StatutoryDeadline string  `json:"statutory_deadline_prague"`
	HardAutoCap       string  `json:"hard_auto_send_cap_prague"`
	Urgency           string  `json:"urgency"`
	HoursRemaining    float64 `json:"hours_remaining"`
	WorkingDaysRule   int     `json:"working_days_rule"`
	LegalBasis        string  `json:"legal_basis"`
}

// CalculateUbyPortDeadline computes the exact statutory Czech Foreign Police
// filing deadline for an arrival date (YYYY-MM-DD) using go/internal/deadlines.
func CalculateUbyPortDeadline(arrivalISO string, now time.Time) (DeadlineCalcResult, error) {
	raw := strings.TrimSpace(arrivalISO)
	checkIn, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return DeadlineCalcResult{}, fmt.Errorf("arrival_date must be YYYY-MM-DD")
	}
	dl := deadlines.ReportingDeadline(checkIn)
	hardCap := dl.Add(-6 * time.Hour)
	localNow := deadlines.LocalNow(now)
	hours := deadlines.HoursLeft(checkIn, localNow)
	return DeadlineCalcResult{
		ArrivalDate:       raw,
		StatutoryDeadline: dl.Format("2006-01-02 15:04:05") + " Europe/Prague",
		HardAutoCap:       hardCap.Format("2006-01-02 15:04:05") + " Europe/Prague",
		Urgency:           deadlines.Urgency(checkIn, localNow),
		HoursRemaining:    float64(int(hours*10)) / 10.0,
		WorkingDaysRule:   deadlines.ReportingWorkingDays,
		LegalBasis:        "§ 102 zákon č. 326/1999 Sb. (3 working days from arrival; Mon-Fri counted as working days)",
	}, nil
}

// ReportingDutyResult explains whether a guest nationality must be filed to UbyPort.
type ReportingDutyResult struct {
	NationalityISO3 string `json:"nationality_iso3"`
	KnownCountry    bool   `json:"known_country"`
	MustFileUbyPort bool   `json:"must_file_ubyport"`
	HouseBookDuty   bool   `json:"house_book_duty"`
	StayFeeBookDuty bool   `json:"stay_fee_book_duty"`
	SummaryEN       string `json:"summary_en"`
	SummaryCS       string `json:"summary_cs"`
}

// CheckReportingDuty determines Czech UbyPort + house-book duties for an ISO-3 nationality code.
func CheckReportingDuty(nationalityISO3 string) ReportingDutyResult {
	code := strings.ToUpper(strings.TrimSpace(nationalityISO3))
	known := validation.KnownCountry(code)
	if code == "CZE" {
		return ReportingDutyResult{
			NationalityISO3: code,
			KnownCountry:    true,
			MustFileUbyPort: false,
			HouseBookDuty:   false,
			StayFeeBookDuty: true,
			SummaryEN:       "Czech citizens are NOT reported to the Foreign Police (UbyPort). Record them in the municipal stay-fee book (evidenční kniha) only.",
			SummaryCS:       "Čeští občané se nehlásí cizinecké policii (UbyPort). Zapisují se pouze do evidenční knihy pro poplatek z pobytu.",
		}
	}
	isForeign := known && code != "CZE"
	return ReportingDutyResult{
		NationalityISO3: code,
		KnownCountry:    known,
		MustFileUbyPort: isForeign,
		HouseBookDuty:   isForeign,
		StayFeeBookDuty: true,
		SummaryEN:       "Foreign nationals (including EU/Slovak citizens) MUST be recorded in the house book (domovní kniha) and reported to Czech Foreign Police via UbyPort within 3 working days.",
		SummaryCS:       "Cizí státní příslušníci (včetně občanů EU a Slovenska) musí být zapsáni v domovní knize a nahlášeni cizinecké policii přes UbyPort do 3 pracovních dnů.",
	}
}
