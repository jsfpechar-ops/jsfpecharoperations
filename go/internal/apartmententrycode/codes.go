package apartmententrycode

import (
	"regexp"
	"strings"
	"time"
)

// Code types the host can pick (brief 2036 / D1).
var Types = []string{"gate", "building_entrance", "garage", "bike_room", "other"}

var codeRE = regexp.MustCompile(`^[A-Za-z0-9*#-]{1,32}$`)

// Mask shows a saved code without revealing it (last character hint only).
func Mask(plain string) string {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "••••"
	}
	runes := []rune(plain)
	return "••••" + string(runes[len(runes)-1:])
}

// DisplayDate formats YYYY-MM-DD for the host UI (dd.mm.yyyy).
func DisplayDate(iso string, loc *time.Location) string {
	if iso == "" {
		return ""
	}
	if len(iso) < 10 {
		return ""
	}
	d, err := time.ParseInLocation("2006-01-02", iso[:10], loc)
	if err != nil {
		return ""
	}
	return d.Format("02.01.2006")
}

// TodayISO is the calendar date used for valid_until checks.
func TodayISO(at time.Time, loc *time.Location) string {
	return at.In(loc).Format("2006-01-02")
}

// TypeLabelKey is the i18n key for a row label (access_page.type.* or custom).
func TypeLabelKey(codeType, custom string) (key string, customLabel string) {
	if codeType == "other" && strings.TrimSpace(custom) != "" {
		return "", strings.TrimSpace(custom)
	}
	return "access_page.type." + codeType, ""
}

// SaveForm is posted entry-code fields before validation.
type SaveForm struct {
	Open                                            bool
	Position                                        int
	CodeType, CustomLabel, ValidUntil, Instructions string
	Errors                                          map[string]string
	IsNew                                           bool
}

// ValidateSave checks a save form; errKeys are flash.error.access_page.* values.
func ValidateSave(form *SaveForm, code string, at time.Time, loc *time.Location) {
	today := TodayISO(at, loc)
	form.Errors = map[string]string{}
	typ := form.CodeType
	okType := false
	for _, t := range Types {
		if t == typ {
			okType = true
			break
		}
	}
	if !okType {
		form.Errors["code_type"] = "flash.error.access_page.type"
	}
	label := strings.TrimSpace(form.CustomLabel)
	if typ == "other" {
		form.CustomLabel = label
		if label == "" {
			form.Errors["custom_label"] = "flash.error.access_page.other_label"
		} else if len([]rune(label)) > 60 {
			form.Errors["custom_label"] = "flash.error.access_page.other_label"
		}
	}
	if code == "" || !codeRE.MatchString(code) {
		form.Errors["code"] = "flash.error.access_page.code"
	}
	until := strings.TrimSpace(form.ValidUntil)
	if until != "" {
		if _, err := time.ParseInLocation("2006-01-02", until, loc); err != nil {
			form.Errors["valid_until"] = "flash.error.access_page.valid_until"
		} else if until < today {
			form.Errors["valid_until"] = "flash.error.access_page.valid_until"
		}
	} else {
		until = ""
	}
	form.ValidUntil = until
	form.Instructions = strings.TrimSpace(form.Instructions)
	if len([]rune(form.Instructions)) > 300 {
		form.Errors["instructions"] = "flash.error.access_page.instructions"
	}
}

// IsActive reports whether a row counts as active on the given day (ISO date).
func IsActive(validUntilISO, todayISO string) bool {
	if validUntilISO == "" {
		return true
	}
	return validUntilISO >= todayISO
}
