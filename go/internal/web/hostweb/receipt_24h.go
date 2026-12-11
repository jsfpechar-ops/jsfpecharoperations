package hostweb

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Receipt24h counts what the autopilot did for the host in the last 24 hours.
type Receipt24h struct {
	LeonReplies     int
	UbyportAccepted int
	PINsScheduled   int
}

// Total is the sum of every counted action. Zero hides the receipt strip.
func (r Receipt24h) Total() int {
	return r.LeonReplies + r.UbyportAccepted + r.PINsScheduled
}

// Receipt24hStore is optional. A store that can count the receipt implements it;
// any other store shows no strip.
type Receipt24hStore interface {
	CountReceipt24h(ctx context.Context, ownerID int64, since time.Time) (Receipt24h, error)
}

// loadReceipt24h returns the receipt for the last 24 hours. Any failure or a
// store without the optional interface yields zeros, so Today never breaks.
func loadReceipt24h(ctx context.Context, store UltraTodayStore, ownerID int64, now time.Time) Receipt24h {
	rs, ok := store.(Receipt24hStore)
	if !ok {
		return Receipt24h{}
	}
	rc, err := rs.CountReceipt24h(ctx, ownerID, now.Add(-24*time.Hour))
	if err != nil {
		return Receipt24h{}
	}
	return rc
}

// BuildReceipt24hLine renders the one-line strip, or "" when nothing happened.
func BuildReceipt24hLine(rc Receipt24h, lang string) string {
	if rc.Total() == 0 {
		return ""
	}
	labels := ultraTodayLabels(lang)
	var parts []string
	if rc.LeonReplies > 0 {
		parts = append(parts, receiptPart(labels, "ultra.receipt.leon", rc.LeonReplies))
	}
	if rc.UbyportAccepted > 0 {
		parts = append(parts, receiptPart(labels, "ultra.receipt.filings", rc.UbyportAccepted))
	}
	if rc.PINsScheduled > 0 {
		parts = append(parts, receiptPart(labels, "ultra.receipt.pins", rc.PINsScheduled))
	}
	return labels["ultra.receipt.label"] + ": " + strings.Join(parts, labels["ultra.receipt.sep"])
}

func receiptPart(labels map[string]string, key string, n int) string {
	if n == 1 {
		return labels[key+"_one"]
	}
	if n >= 2 && n <= 4 {
		if few, ok := labels[key+"_few"]; ok && few != "" {
			return fmt.Sprintf(few, n)
		}
	}
	return fmt.Sprintf(labels[key+"_many"], n)
}
