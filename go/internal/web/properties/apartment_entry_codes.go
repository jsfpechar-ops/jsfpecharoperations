package properties

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

func entryCodeLabel(lang, key, custom string) string {
	if custom != "" {
		return custom
	}
	if strings.HasPrefix(key, "access_page.type.") {
		key = "property_page.entry_codes.type." + strings.TrimPrefix(key, "access_page.type.")
	}
	if key == "access_page.preview.door" {
		key = "property_page.entry_codes.preview.door"
	}
	return detailT(lang, key)
}

// detailEntryAccess is inline entry codes on the property page (#sec-lock).
type detailEntryAccess struct {
	PostURL          string
	ReturnTo         string
	AccessURL        string
	Codes            []apartmententrycode.RowView
	Preview          []apartmententrycode.PreviewLine
	PreviewEmpty     bool
	CanAdd           bool
	HasLock          bool
	Active           int
	Form             *apartmententrycode.SaveForm
	TypeOptions      [][]string
	DoorInstructions string
}

func apartmentHasActiveLock(lockProvider, lockID string) bool {
	return strings.TrimSpace(lockProvider) == "ttlock" && strings.TrimSpace(lockID) != ""
}

func (s *Pages) detailEntryCodes(ctx context.Context, lang string, a *detailApt, add, edit string, at time.Time, getenv func(string) string) (*detailEntryAccess, error) {
	keys, err := secure.LoadDataKeys(getenv)
	if err != nil {
		return nil, err
	}
	hasLock := apartmentHasActiveLock(a.LockProvider, a.LockID)
	label := func(key, custom string) string { return entryCodeLabel(lang, key, custom) }
	view, err := apartmententrycode.LoadHost(ctx, s.pool, keys, a.ID, at, hasLock, label)
	if err != nil {
		return nil, err
	}
	base := "/apartments/" + strconv.FormatInt(a.ID, 10)
	form := apartmententrycode.OpenForm(add, edit, view.Codes)
	return &detailEntryAccess{
		PostURL:   base + "/access",
		ReturnTo:  base + "?view=settings&section=lock#sec-lock",
		AccessURL: base + "/access?return_to=" + url.QueryEscape(base+"#sec-lock"),
		Codes:     view.Codes, Preview: view.Preview, PreviewEmpty: view.PreviewEmpty,
		CanAdd: view.CanAdd, HasLock: view.HasLock, Active: view.ActiveCount,
		Form: form, TypeOptions: view.TypeOptions, DoorInstructions: view.DoorInstructions,
	}, nil
}
