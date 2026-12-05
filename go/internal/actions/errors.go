package actions

import (
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

// FromUbyPortCode maps a raw UbyPort error code (e.g. "ERR_CZE_150", "106", "112")
// into a localized ActionError with explicit fixer attribution (plan C6 + T1).
//
// T1 rule: code 150 on a record UbyHost previously sent means the police
// register already holds our filing and is treated as accepted (returns nil).
// Code 150 on a record UbyHost never sent returns ErrUbyPortDuplicate for host review.
func FromUbyPortCode(rawCode string, sentByUbyHost bool) *ActionError {
	code := ubyport.NormaliseCode(rawCode)
	if code == "" {
		return nil
	}
	if ubyport.IsAcceptedCode(code, nil) {
		return nil
	}
	if code == "150" {
		if sentByUbyHost {
			return nil
		}
		return &ActionError{
			Code:      ErrUbyPortDuplicate,
			MessageCS: "UbyPort hlásí duplicitní záznam (kód 150), který neodešel z UbyHostu. Zkontrolujte prosím, zda host již nebyl nahlášen jinde.",
			MessageEN: "UbyPort reported a duplicate record (code 150) that UbyHost did not previously send. Check whether this guest was already filed elsewhere.",
			Fixer:     "host",
		}
	}
	if code == "106" {
		return &ActionError{
			Code:      ErrUbyPortRejected,
			MessageCS: "UbyPort odmítl neplatný údaj hosta (kód 106). Zkontrolujte číslo dokladu, datum narození a státní občanství.",
			MessageEN: "UbyPort rejected an invalid guest field (code 106). Verify document number, birth date, and nationality.",
			Field:     "guest",
			Fixer:     "guest",
		}
	}
	return &ActionError{
		Code:      ErrUbyPortRejected,
		MessageCS: fmt.Sprintf("UbyPort odmítl hlášení s kódem %s. Zkontrolujte údaje pobytu a hosta a odešlete znovu.", code),
		MessageEN: fmt.Sprintf("UbyPort rejected the filing with code %s. Review the stay and guest fields and re-file.", code),
		Fixer:     "host",
	}
}

// FromUbyPortTransportError translates an ubyport.Client transport cause into
// a structured localized ActionError.
func FromUbyPortTransportError(cause string) *ActionError {
	switch strings.ToLower(strings.TrimSpace(cause)) {
	case "auth":
		return &ActionError{
			Code:      ErrUbyPortAuth,
			MessageCS: "UbyPort odmítl přihlašovací údaje webové služby (UBY-WS). Zkontrolujte přihlášení v nastavení ubytování.",
			MessageEN: "UbyPort rejected the web-service credentials (UBY-WS). Check your police setup in property settings.",
			Field:     "uby_ws_user",
			Fixer:     "host",
		}
	default:
		return &ActionError{
			Code:      ErrUbyPortTransport,
			MessageCS: "Služba UbyPort je dočasně nedostupná nebo neodpověděla včas. Systém hlášení zkusí odeslat znovu.",
			MessageEN: "The UbyPort service is temporarily unreachable or timed out. UbyHost will retry automatically.",
			Fixer:     "system",
		}
	}
}
