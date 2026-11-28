package apartmententrycode

// TypeLabel is the guest-facing label for a code row: custom text for type other, else catalog.
func TypeLabel(t func(string) string, codeType, custom string) string {
	if codeType == "other" && custom != "" {
		return custom
	}
	return t("entry_code.type." + codeType)
}
