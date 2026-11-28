package ai

// GET and POST /apartments/{id}/access (brief 2036): entry codes for hosts,
// guest-order preview, TTLock door-code status. No outbound requests.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

func init() {
	guideAdd("GET", "/apartments/{id}/access", (*guideServer).accessPage)
	guideAdd("POST", "/apartments/{id}/access", (*guideServer).accessPost)
}

var (
	accessCodeTypes = []string{"gate", "building_entrance", "garage", "bike_room", "other"}
	accessCodeRe    = regexp.MustCompile(`^[A-Za-z0-9*#-]{1,32}$`)
)

// accessCode is one row on the host page (masked, never plaintext).
type accessCode struct {
	Position      int
	Type, Label   string
	Masked, Until string
	ValidUntilISO string
	Expired       bool
}

type accessPreviewLine struct {
	Label, Masked string
	Door          bool
}

type accessForm = apartmententrycode.SaveForm

type accessData struct {
	Apartment           *guideApartment
	Base, GuideBase     string
	Codes               []accessCode
	Preview             []accessPreviewLine
	PreviewExternalHost string
	PreviewEmpty        bool
	HasLock             bool
	CanAdd              bool
	Form                *accessForm
	TypeOptions         [][]string
}

func (s *guideServer) accessKeys() (*secure.MultiFernet, error) {
	return secure.LoadDataKeys(s.getenv)
}

func (s *guideServer) accessLoad(ctx context.Context, apt int64, lang string, at time.Time) (*accessData, error) {
	t := func(key string) string { return guideCatalog.T(lang, key, nil) }
	loc := at.Location()
	var lockID, extURL string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(lock_id, ''), COALESCE(guide_external_url, '') FROM apartment WHERE id = $1`, apt).
		Scan(&lockID, &extURL); err != nil {
		return nil, err
	}
	hasLock := strings.TrimSpace(lockID) != ""
	keys, err := s.accessKeys()
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT position, code_type, COALESCE(custom_label, ''), code_enc, COALESCE(valid_until, '')
FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, apt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var codes []accessCode
	var orderRows []apartmententrycode.Row
	today := apartmententrycode.TodayISO(at, loc)
	for rows.Next() {
		var c accessCode
		var enc, until string
		if err := rows.Scan(&c.Position, &c.Type, &c.Label, &enc, &until); err != nil {
			return nil, err
		}
		plain, err := keys.DecryptField(enc, at)
		if err != nil {
			return nil, err
		}
		c.Masked = apartmententrycode.Mask(plain)
		c.ValidUntilISO = until
		c.Until = apartmententrycode.DisplayDate(until, loc)
		if until != "" && until < today {
			c.Expired = true
		}
		codes = append(codes, c)
		orderRows = append(orderRows, apartmententrycode.Row{Position: c.Position, CodeType: c.Type})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byPos := make(map[int]accessCode, len(codes))
	for _, c := range codes {
		byPos[c.Position] = c
	}
	var preview []accessPreviewLine
	for _, slot := range apartmententrycode.EntryCodeGuestOrder(orderRows, hasLock) {
		if slot.Door {
			preview = append(preview, accessPreviewLine{Label: t("access_page.preview.door"), Door: true})
			continue
		}
		c := byPos[slot.Row.Position]
		key, custom := apartmententrycode.TypeLabelKey(c.Type, c.Label)
		lbl := t(key)
		if custom != "" {
			lbl = custom
		}
		preview = append(preview, accessPreviewLine{Label: lbl, Masked: c.Masked})
	}
	extHost := ""
	if extURL != "" {
		if u, err := url.Parse(extURL); err == nil {
			extHost = strings.ToLower(u.Hostname())
		}
	}
	previewEmpty := len(preview) == 0
	typeOpts := make([][]string, 0, len(accessCodeTypes))
	for _, typ := range accessCodeTypes {
		typeOpts = append(typeOpts, []string{typ, t("access_page.type." + typ)})
	}
	return &accessData{
		Codes: codes, Preview: preview, PreviewExternalHost: extHost, PreviewEmpty: previewEmpty,
		HasLock: hasLock, CanAdd: len(codes) < 3, TypeOptions: typeOpts,
	}, nil
}

func accessOpenForm(r *http.Request, codes []accessCode) *accessForm {
	return apartmententrycode.OpenForm(guideQueryValue(r, "add"), guideQueryValue(r, "edit"), toRowViews(codes))
}

func toRowViews(codes []accessCode) []apartmententrycode.RowView {
	out := make([]apartmententrycode.RowView, len(codes))
	for i, c := range codes {
		out[i] = apartmententrycode.RowView{Position: c.Position, Type: c.Type, Label: c.Label, Masked: c.Masked, Until: c.Until, ValidUntilISO: c.ValidUntilISO, Expired: c.Expired}
	}
	return out
}

func (s *guideServer) accessPage(w http.ResponseWriter, r *http.Request) {
	q, ok := s.enter(w, r)
	if !ok {
		return
	}
	a, ok := s.home(w, q)
	if !ok {
		return
	}
	base := "/apartments/" + strconv.FormatInt(a.ID, 10) + "/access"
	data, err := s.accessLoad(r.Context(), a.ID, q.lang, q.at)
	if err != nil {
		guideFail(w, err)
		return
	}
	data.Apartment = a
	data.Base = base
	data.GuideBase = "/apartments/" + strconv.FormatInt(a.ID, 10) + "/guide"
	data.Form = accessOpenForm(r, data.Codes)
	t := func(key string) string { return guideCatalog.T(q.lang, key, nil) }
	page := layout.Page{
		Title:    t("access_page.title") + " · " + a.InternalName + " · UbyHost",
		BodyKind: "form", V2: true, BackURL: "/apartments/" + strconv.FormatInt(a.ID, 10),
	}
	s.render(w, q, "access", page, http.StatusOK, data)
}

func accessErrKey(field string) string {
	return "flash.error.access_page." + field
}

func accessValidate(form *accessForm, code string, at time.Time, loc *time.Location) {
	apartmententrycode.ValidateSave(form, code, at, loc)
}

func (s *guideServer) accessLowestFree(ctx context.Context, apt int64) (int, error) {
	return apartmententrycode.LowestFree(ctx, s.pool, apt)
}

func (s *guideServer) accessSave(ctx context.Context, q *guideReq, a *guideApartment, form *accessForm, code string) (bool, error) {
	keys, err := s.accessKeys()
	if err != nil {
		return false, err
	}
	existed, err := apartmententrycode.Save(ctx, s.pool, keys, a.ID, form, code, q.at)
	if err != nil {
		return false, err
	}
	detail := fmt.Sprintf("apartment=%d position=%d type=%s", a.ID, form.Position, form.CodeType)
	if err := s.audit(ctx, q, "entry_code_set", detail); err != nil {
		return false, err
	}
	return existed, nil
}

func (s *guideServer) accessClear(ctx context.Context, q *guideReq, apt int64, pos int) error {
	typ, err := apartmententrycode.Clear(ctx, s.pool, apt, pos)
	if err != nil {
		return err
	}
	detail := fmt.Sprintf("apartment=%d position=%d type=%s", apt, pos, typ)
	return s.audit(ctx, q, "entry_code_cleared", detail)
}

func accessBackPath(r *http.Request, aptID int64, fallback string) string {
	if raw, ok := guideFormValue(r, "return_to"); ok && raw != "" {
		prefix := "/apartments/" + strconv.FormatInt(aptID, 10)
		if strings.HasPrefix(raw, prefix) && !strings.Contains(raw, "://") {
			return raw
		}
	}
	return fallback
}

func (s *guideServer) accessPost(w http.ResponseWriter, r *http.Request) {
	q, ok := s.enter(w, r)
	if !ok {
		return
	}
	a, ok := s.home(w, q)
	if !ok {
		return
	}
	page := "/apartments/" + strconv.FormatInt(a.ID, 10) + "/access"
	back := func(path string) string { return accessBackPath(r, a.ID, path) }
	action, _ := guideFormValue(r, "action")
	switch action {
	case "clear":
		raw, ok := guideFormValue(r, "position")
		if !ok {
			q.back(w, back(page), hostweb.Flash{}, hostweb.Flash{})
			return
		}
		pos, _ := strconv.Atoi(raw)
		if err := s.accessClear(r.Context(), q, a.ID, pos); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				q.back(w, back(page), hostweb.Flash{}, hostweb.Flash{})
				return
			}
			guideFail(w, err)
			return
		}
		q.back(w, back(page), q.flash("flash.access_page.cleared", nil), hostweb.Flash{})
		return
	case "save":
		form := &accessForm{Errors: map[string]string{}}
		if raw, ok := guideFormValue(r, "position"); ok && raw != "" {
			form.Position, _ = strconv.Atoi(raw)
		}
		form.CodeType, _ = guideFormValue(r, "code_type")
		form.CustomLabel, _ = guideFormValue(r, "custom_label")
		form.ValidUntil, _ = guideFormValue(r, "valid_until")
		code, _ := guideFormValue(r, "code")
		loc := q.at.Location()
		accessValidate(form, code, q.at, loc)
		if len(form.Errors) > 0 {
			errPath := page + "?add=1#entry-codes"
			if form.Position >= 1 {
				errPath = fmt.Sprintf("%s?edit=%d#entry-codes", page, form.Position)
			}
			var errKey string
			for _, k := range []string{"code_type", "custom_label", "code", "valid_until"} {
				if key, ok := form.Errors[k]; ok {
					errKey = key
					break
				}
			}
			q.back(w, back(errPath), hostweb.Flash{}, q.flash(errKey, nil))
			return
		}
		var n int64
		if err := s.pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM apartment_entry_code WHERE apartment_id = $1`, a.ID).Scan(&n); err != nil {
			guideFail(w, err)
			return
		}
		if form.Position < 1 && n >= 3 {
			q.back(w, back(page+"?add=1#entry-codes"), hostweb.Flash{}, q.flash("flash.error.access_page.limit", nil))
			return
		}
		replaced, err := s.accessSave(r.Context(), q, a, form, code)
		if err != nil {
			if err.Error() == "limit" {
				q.back(w, back(page), hostweb.Flash{}, q.flash("flash.error.access_page.limit", nil))
				return
			}
			guideFail(w, err)
			return
		}
		key := "flash.access_page.saved"
		if replaced {
			key = "flash.access_page.replaced"
		}
		q.back(w, back(page+"#entry-codes"), q.flash(key, nil), hostweb.Flash{})
		return
	default:
		q.back(w, back(page), hostweb.Flash{}, hostweb.Flash{})
	}
}
