package ai

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

const spdMaxMessageRunes = 60

var (
	spdIBANRE = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{10,30}$`)
	spdVSRE   = regexp.MustCompile(`^[0-9]{1,10}$`)
)

// BuildUpsellSPDPayload returns a Czech SPD*1.0 QR Platba string in whole CZK.
// It only formats text; no payment card or PCI data is involved.
func BuildUpsellSPDPayload(iban string, amountCZK int, reference string, msg string) (string, error) {
	if amountCZK <= 0 {
		return "", errors.New("ai: SPD amount must be a positive whole CZK amount")
	}
	account := strings.ToUpper(strings.Join(strings.Fields(iban), ""))
	if len(account) < 15 || len(account) > 34 || !spdIBANRE.MatchString(account) {
		return "", errors.New("ai: SPD IBAN is malformed")
	}
	vs := strings.Join(strings.Fields(reference), "")
	if vs != "" && !spdVSRE.MatchString(vs) {
		return "", errors.New("ai: SPD reference must be up to 10 digits")
	}
	if strings.ContainsRune(msg, '*') {
		return "", errors.New("ai: SPD message must not contain '*'")
	}
	if utf8.RuneCountInString(msg) > spdMaxMessageRunes {
		return "", errors.New("ai: SPD message exceeds 60 characters")
	}
	parts := []string{
		"SPD",
		"1.0",
		"ACC:" + account,
		"AM:" + strconv.Itoa(amountCZK) + ".00",
		"CC:CZK",
	}
	if vs != "" {
		parts = append(parts, "X-VS:"+vs)
	}
	if clean := stayfee.ASCIIUpper(msg, spdMaxMessageRunes); clean != "" {
		parts = append(parts, "MSG:"+clean)
	}
	return strings.Join(parts, "*"), nil
}
