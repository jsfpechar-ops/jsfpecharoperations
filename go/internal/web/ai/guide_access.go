package ai

// GET and POST /apartments/{id}/access (brief 2036): entry codes for hosts,
// guest-order preview, TTLock door-code status. No outbound requests.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

// accessCode is one row on the host page (masked, never plaintext).
type accessCode struct {
	Position      int
	Type, Label   string
	Masked, Until string
	ValidUntilISO string
	Instructions  string
	Expired       bool
}

type accessPreviewLine struct {
	Key           string
	Label, Masked string
	Door          bool
	CanMoveUp     bool
	CanMoveDown   bool
}

type accessForm = apartmententrycode.SaveForm

type accessData struct {
	Apartment           *guideApartment
	Base, GuideBase     string
	BackHref, BackLabel string
	Codes               []accessCode
	Preview             []accessPreviewLine
	PreviewExternalHost string
	PreviewEmpty        bool
	HasLock             bool
	CanAdd              bool
	Form                *accessForm
	TypeOptions         [][]string
	DoorInstructions    string
}

func (s *guideServer) accessKeys() (*secure.MultiFernet, error) {
	return secure.LoadDataKeys(s.getenv)
}

func accessHasActiveLock(lockProvider, lockID string) bool {
	return strings.TrimSpace(lockProvider) == "ttlock" && strings.TrimSpace(lockID) != ""
}

func (s *guideServer) accessLoad(ctx context.Context, apt int64, lang string, at time.Time) (*accessData, error) {
	t := func(key string) string { return guideCatalog.T(lang, key, nil) }
	var lockProvider, lockID, extURL string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(lock_provider, ''), COALESCE(lock_id, ''), COALESCE(guide_external_url, '') FROM apartment WHERE id = $1`, apt).
		Scan(&lockProvider, &lockID, &extURL); err != nil {
		return nil, err
	}
	hasLock := accessHasActiveLock(lockProvider, lockID)
	keys, err := s.accessKeys()
	if err != nil {
		return nil, err
	}
	label := func(key, custom string) string {
		if custom != "" {
			return custom
		}
		return t(key)
	}
	view, err := apartmententrycode.LoadHost(ctx, s.pool, keys, apt, at, hasLock, label)
	if err != nil {
		return nil, err
	}
	codes := make([]accessCode, len(view.Codes))
	for i, c := range view.Codes {
		codes[i] = accessCode{
			Position: c.Position, Type: c.Type, Label: c.Label, Masked: c.Masked,
			Until: c.Until, ValidUntilISO: c.ValidUntilISO, Instructions: c.Instructions, Expired: c.Expired,
		}
	}
	preview := make([]accessPreviewLine, len(view.Preview))
	for i, p := range view.Preview {
		preview[i] = accessPreviewLine{Key: p.Key, Label: p.Label, Masked: p.Masked, Door: p.Door, CanMoveUp: p.CanMoveUp, CanMoveDown: p.CanMoveDown}
	}
	_, extHost := apartmententrycode.ExternalGuideHost(extURL)
	return &accessData{
		Codes: codes, Preview: preview, PreviewExternalHost: extHost, PreviewEmpty: view.PreviewEmpty,
		HasLock: hasLock, CanAdd: view.CanAdd, TypeOptions: view.TypeOptions, DoorInstructions: view.DoorInstructions,
	}, nil
}

func accessOpenForm(r *http.Request, codes []accessCode) *accessForm {
	return apartmententrycode.OpenForm(guideQueryValue(r, "add"), guideQueryValue(r, "edit"), toRowViews(codes))
}

func toRowViews(codes []accessCode) []apartmententrycode.RowView {
	out := make([]apartmententrycode.RowView, len(codes))
	for i, c := range codes {
		out[i] = apartmententrycode.RowView{Position: c.Position, Type: c.Type, Label: c.Label, Masked: c.Masked, Until: c.Until, ValidUntilISO: c.ValidUntilISO, Instructions: c.Instructions, Expired: c.Expired}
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
	backHref := "/apartments/" + strconv.FormatInt(a.ID, 10)
	if raw := guideQueryValue(r, "return_to"); raw != "" && !strings.ContainsAny(raw, "\r\n\\") && !strings.Contains(raw, "://") {
		if raw == backHref || strings.HasPrefix(raw, backHref+"/") || strings.HasPrefix(raw, backHref+"?") || strings.HasPrefix(raw, backHref+"#") {
			backHref = raw
		}
	}
	data.BackHref = backHref
	data.BackLabel = a.InternalName
	t := func(key string) string { return guideCatalog.T(q.lang, key, nil) }
	if backHref == data.GuideBase || strings.HasPrefix(backHref, data.GuideBase+"?") || strings.HasPrefix(backHref, data.GuideBase+"#") {
		data.BackLabel = t("guest_guide.title")
	}
	data.Form = accessOpenForm(r, data.Codes)
	page := layout.Page{
		Title:    t("access_page.title") + " · " + a.InternalName + " · UbyHost",
		BodyKind: "form", V2: true, BackURL: backHref,
	}
	s.render(w, q, "access", page, http.StatusOK, data)
}

func accessValidate(form *accessForm, code string, at time.Time, loc *time.Location) {
	apartmententrycode.ValidateSave(form, code, at, loc)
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
		form.Instructions, _ = guideFormValue(r, "instructions")
		code, _ := guideFormValue(r, "code")
		loc := q.at.Location()
		accessValidate(form, code, q.at, loc)
		if len(form.Errors) > 0 {
			errPath := page + "?add=1#entry-codes"
			if form.Position >= 1 {
				errPath = fmt.Sprintf("%s?edit=%d#entry-codes", page, form.Position)
			}
			var errKey string
			for _, k := range []string{"code_type", "custom_label", "code", "valid_until", "instructions"} {
				if key, ok := form.Errors[k]; ok {
					errKey = key
					break
				}
			}
			redirect := back(errPath)
			if _, hasReturn := guideFormValue(r, "return_to"); hasReturn {
				redirect = accessInlineErrRedirect(r, a.ID, form, errPath)
			}
			q.back(w, redirect, hostweb.Flash{}, q.flash(errKey, nil))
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
	case "move":
		slot, _ := guideFormValue(r, "slot")
		dir, _ := guideFormValue(r, "dir")
		var lockProvider, lockID string
		_ = s.pool.QueryRow(r.Context(), `SELECT COALESCE(lock_provider, ''), COALESCE(lock_id, '') FROM apartment WHERE id = $1`, a.ID).
			Scan(&lockProvider, &lockID)
		hasLock := accessHasActiveLock(lockProvider, lockID)
		if err := apartmententrycode.MoveOrder(r.Context(), s.pool, a.ID, hasLock, slot, dir); err != nil {
			guideFail(w, err)
			return
		}
		q.back(w, back(page+"#entry-codes"), q.flash("flash.access_page.saved", nil), hostweb.Flash{})
		return
	case "reveal":
		raw, _ := guideFormValue(r, "position")
		pos, err := strconv.Atoi(raw)
		if err != nil || pos < 1 || pos > 3 {
			http.NotFound(w, r)
			return
		}
		keys, err := s.accessKeys()
		if err != nil {
			guideFail(w, err)
			return
		}
		plain, err := apartmententrycode.LoadPlain(r.Context(), s.pool, keys, a.ID, pos, q.at)
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			guideFail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"code": plain})
		return
	case "door_instructions":
		instr, _ := guideFormValue(r, "door_instructions")
		if err := apartmententrycode.SaveDoorInstructions(r.Context(), s.pool, a.ID, instr); err != nil {
			if err.Error() == "instructions_too_long" {
				q.back(w, back(page+"#entry-codes"), hostweb.Flash{}, q.flash("flash.error.access_page.instructions", nil))
				return
			}
			guideFail(w, err)
			return
		}
		q.back(w, back(page+"#entry-codes"), q.flash("flash.access_page.saved", nil), hostweb.Flash{})
		return
	default:
		q.back(w, back(page), hostweb.Flash{}, hostweb.Flash{})
	}
}
