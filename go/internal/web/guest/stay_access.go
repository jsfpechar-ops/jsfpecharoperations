package guest

import (
	"context"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/doorcodes"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

// stayAccessLine is one code row in arrival order on the stay page.
type stayAccessLine struct {
	Position int
	Label    string
	Code     string
	Long     bool
	Door     *doorCodeCard
}

// stayAccessBlock is the "How to get in" section; ShowTitle when any line is present.
type stayAccessBlock struct {
	ShowTitle bool
	Lines     []stayAccessLine
}

// stayGuideBlock is the single "Your guide" card (UbyHost guide and/or external link).
type stayGuideBlock struct {
	OpenOursURL   string
	ExternalURL   string
	ExternalHost  string
	ShowHostExtra bool // secondary host link when both guides exist
}

func codeLong(code string) bool { return len([]rune(code)) > 12 }

type loadedEntryCode struct {
	Position    int
	CodeType    string
	CustomLabel string
	Plain       string
}

func stayHasActiveLock(lockProvider, lockID string) bool {
	return strings.TrimSpace(lockProvider) == "ttlock" && strings.TrimSpace(lockID) != ""
}

func (d stayClaimDeps) loadEntryCodesStay(ctx context.Context, aptID int64, dateFrom, dateTo string) ([]loadedEntryCode, bool, error) {
	if BookedLevel(dateFrom, dateTo, PragueToday(d.now)) != "booked" {
		return nil, false, nil
	}
	var lockProvider, lockID string
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE(lock_provider, ''), COALESCE(lock_id, '') FROM apartment WHERE id = $1`, aptID).
		Scan(&lockProvider, &lockID); err != nil {
		return nil, false, err
	}
	hasLock := stayHasActiveLock(lockProvider, lockID)
	keys, err := secure.LoadDataKeys(d.getenv)
	if err != nil {
		return nil, hasLock, err
	}
	rows, err := d.pool.Query(ctx, `SELECT position, code_type, COALESCE(custom_label, ''), code_enc, COALESCE(valid_until::text, '')
FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, aptID)
	if err != nil {
		return nil, hasLock, err
	}
	defer rows.Close()
	now := d.now()
	var orderRows []apartmententrycode.Row
	byPos := make(map[int]loadedEntryCode)
	for rows.Next() {
		var pos int
		var typ, label, enc, until string
		if err := rows.Scan(&pos, &typ, &label, &enc, &until); err != nil {
			return nil, hasLock, err
		}
		if !apartmententrycode.ValidUntilOK(until, now) {
			continue
		}
		plain, err := keys.DecryptField(enc, now)
		if err != nil || plain == "" {
			continue
		}
		row := loadedEntryCode{Position: pos, CodeType: typ, CustomLabel: label, Plain: plain}
		byPos[pos] = row
		orderRows = append(orderRows, apartmententrycode.Row{Position: pos, CodeType: typ})
	}
	if err := rows.Err(); err != nil {
		return nil, hasLock, err
	}
	var out []loadedEntryCode
	for _, slot := range apartmententrycode.EntryCodeGuestOrder(orderRows, hasLock) {
		if slot.Door {
			continue
		}
		out = append(out, byPos[slot.Row.Position])
	}
	return out, hasLock, nil
}

func (d stayClaimDeps) buildStayAccess(ctx context.Context, aptID int64, stay *scStay, door *doorcodes.Shown, t func(string, ...any) string) *stayAccessBlock {
	codes, hasLock, err := d.loadEntryCodesStay(ctx, aptID, stay.dateFrom, stay.dateTo)
	if err != nil {
		codes = nil
	}
	doorCard := doorCodeCardFrom(door)
	var orderRows []apartmententrycode.Row
	for _, c := range codes {
		orderRows = append(orderRows, apartmententrycode.Row{Position: c.Position, CodeType: c.CodeType})
	}
	slots := apartmententrycode.EntryCodeGuestOrder(orderRows, hasLock)
	byPos := make(map[int]loadedEntryCode, len(codes))
	for _, c := range codes {
		byPos[c.Position] = c
	}
	label := func(k string) string { return t(k) }
	var lines []stayAccessLine
	for _, slot := range slots {
		if slot.Door {
			if doorCard == nil {
				continue
			}
			lines = append(lines, stayAccessLine{Label: t("door_code_title"), Door: doorCard})
			continue
		}
		c := byPos[slot.Row.Position]
		lines = append(lines, stayAccessLine{
			Position: c.Position,
			Label:    apartmententrycode.TypeLabel(label, c.CodeType, c.CustomLabel),
			Code:     c.Plain,
			Long:     codeLong(c.Plain),
		})
	}
	if len(lines) == 0 {
		if doorCard == nil {
			return nil
		}
		lines = []stayAccessLine{{Label: t("door_code_title"), Door: doorCard}}
	}
	return &stayAccessBlock{ShowTitle: len(lines) > 0, Lines: lines}
}

func (d stayClaimDeps) buildStayGuide(ctx context.Context, apt *Apartment, guideLive bool) (*stayGuideBlock, error) {
	if apt == nil {
		return nil, nil
	}
	var extRaw string
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE(guide_external_url, '') FROM apartment WHERE id = $1`, apt.ID).Scan(&extRaw); err != nil {
		return nil, err
	}
	extURL, extHost := apartmententrycode.ExternalGuideHost(extRaw)
	if !guideLive && extHost == "" {
		return nil, nil
	}
	block := &stayGuideBlock{ExternalURL: extURL, ExternalHost: extHost, ShowHostExtra: guideLive && extHost != ""}
	if guideLive {
		block.OpenOursURL = "guide"
	}
	return block, nil
}
