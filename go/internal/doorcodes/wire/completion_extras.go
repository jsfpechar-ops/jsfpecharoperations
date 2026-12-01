package doorwire

import (
	"context"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/guidemail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

func (c LiveConfirmations) completionEntryCodes(ctx context.Context, aptID int64, lang string) ([]mailnotify.CompletionEntryCode, map[string]any, error) {
	rows, _, err := apartmententrycode.LoadReceiptRows(ctx, c.Pool, aptID, c.now())
	if err != nil {
		return nil, nil, err
	}
	label := func(codeType, custom string) string {
		return apartmententrycode.TypeLabel(func(k string) string { return mailnotify.GuestText(lang, k, nil) }, codeType, custom)
	}
	var codes []mailnotify.CompletionEntryCode
	payload := map[string]any{}
	for _, r := range rows {
		before := r.CodeType == "gate" || r.CodeType == "building_entrance"
		codes = append(codes, mailnotify.CompletionEntryCode{
			Position: r.Position, Label: label(r.CodeType, r.CustomLabel), BeforeDoor: before,
		})
		key := mail.EntryCodePayloadKey(r.Position)
		if key != "" {
			payload[key] = r.Enc
		}
	}
	return codes, payload, nil
}

func (c LiveConfirmations) completionGuide(ctx context.Context, apt *completionApt, resID int64) (*mailnotify.GuestGuide, error) {
	return guidemail.Load(ctx, c.Pool, c.Mailer.Env.PublicBaseURL, apt.ID, resID)
}

func mergePayload(dst map[string]any, extra map[string]any) {
	for k, v := range extra {
		dst[k] = v
	}
}
