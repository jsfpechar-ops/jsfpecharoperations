package ai

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func accessBackPath(r *http.Request, aptID int64, fallback string) string {
	raw, ok := guideFormValue(r, "return_to")
	if !ok || raw == "" {
		return fallback
	}
	if strings.ContainsAny(raw, "\r\n\\") || strings.Contains(raw, "://") {
		return fallback
	}
	prefix := "/apartments/" + strconv.FormatInt(aptID, 10)
	if raw == prefix || strings.HasPrefix(raw, prefix+"/") || strings.HasPrefix(raw, prefix+"?") || strings.HasPrefix(raw, prefix+"#") {
		return raw
	}
	return fallback
}

// accessInlineErrRedirect keeps the property-page inline form open after validation failure.
func accessInlineErrRedirect(r *http.Request, aptID int64, form *accessForm, fallback string) string {
	base := accessBackPath(r, aptID, fallback)
	if base == fallback {
		return fallback
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	if form.Position >= 1 {
		q.Set("entry_edit", strconv.Itoa(form.Position))
	} else {
		q.Set("entry_add", "1")
	}
	u.RawQuery = q.Encode()
	if u.Fragment != "" {
		return u.Path + "?" + u.RawQuery + "#" + u.Fragment
	}
	if u.RawQuery != "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.Path
}
