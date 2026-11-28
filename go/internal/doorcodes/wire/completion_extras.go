package doorwire

import (
	"context"
	"fmt"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/apartmententrycode"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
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

func (c LiveConfirmations) completionGuide(ctx context.Context, apt *completionApt, resID int64) (*mailnotify.CompletionGuide, error) {
	var token, extRaw string
	if err := c.Pool.QueryRow(ctx, `SELECT COALESCE(permalink_token,''), COALESCE(guide_external_url,'') FROM apartment WHERE id = $1`, apt.ID).
		Scan(&token, &extRaw); err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	extURL, extHost := apartmententrycode.ExternalGuideHost(extRaw)
	guideLive := false
	if apt.ID != 0 {
		env := ai.HavelEnv(func(k string) (string, bool) { v := c.Mailer.Getenv(k); return v, v != "" })
		items, err := ai.LeonStore{HavelStore: ai.HavelStore{Pool: c.Pool, Env: env}}.Items(ctx, apt.ID)
		if err == nil {
			guideLive = ai.LeonProgressOf(items).Live
		}
	}
	if !guideLive && extURL == "" {
		return nil, nil
	}
	base := strings.TrimRight(c.Mailer.Env.PublicBaseURL, "/")
	g := &mailnotify.CompletionGuide{ExternalURL: extURL, ExternalHost: extHost, GuideLive: guideLive}
	if token != "" {
		g.StayURL = fmt.Sprintf("%s/l/%s/%d", base, token, resID)
		if guideLive {
			g.GuideURL = g.StayURL + "/guide"
		}
	}
	return g, nil
}

func mergePayload(dst map[string]any, extra map[string]any) {
	for k, v := range extra {
		dst[k] = v
	}
}
