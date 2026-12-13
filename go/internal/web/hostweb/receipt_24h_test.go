package hostweb

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBuildReceipt24hLine(t *testing.T) {
	cases := []struct {
		name string
		rc   Receipt24h
		lang string
		want string
	}{
		{"empty hides strip", Receipt24h{}, "en", ""},
		{"empty cs hides strip", Receipt24h{}, "cs", ""},
		{
			"all three en",
			Receipt24h{LeonReplies: 4, UbyportAccepted: 2, PINsScheduled: 1},
			"en",
			"Handled for you (24h): Leon replied to 4 guests · 2 UbyPort filings accepted · 1 PIN scheduled",
		},
		{
			"singular en",
			Receipt24h{LeonReplies: 1, UbyportAccepted: 1, PINsScheduled: 3},
			"en",
			"Handled for you (24h): Leon replied to 1 guest · 1 UbyPort filing accepted · 3 PINs scheduled",
		},
		{
			"only leon en",
			Receipt24h{LeonReplies: 2},
			"en",
			"Handled for you (24h): Leon replied to 2 guests",
		},
		{
			"only pin cs",
			Receipt24h{PINsScheduled: 1},
			"cs",
			"Vyřízeno za vás (24 h): Naplánován 1 PIN",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BuildReceipt24hLine(tc.rc, tc.lang); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReceipt24hTotal(t *testing.T) {
	if got := (Receipt24h{LeonReplies: 1, UbyportAccepted: 2, PINsScheduled: 3}).Total(); got != 6 {
		t.Fatalf("Total = %d, want 6", got)
	}
	if got := (Receipt24h{}).Total(); got != 0 {
		t.Fatalf("empty Total = %d, want 0", got)
	}
}

type receiptFakeStore struct {
	rc  Receipt24h
	err error
}

func (f receiptFakeStore) NeedsReplyItems(context.Context, int64, string) ([]UltraActionItem, error) {
	return nil, nil
}

func (f receiptFakeStore) OpenPMSExceptions(context.Context, int64, string) ([]UltraActionItem, error) {
	return nil, nil
}

func (f receiptFakeStore) ChannelErrorCount(context.Context, int64) (int, error) { return 0, nil }

func (f receiptFakeStore) CountReceipt24h(context.Context, int64, time.Time) (Receipt24h, error) {
	return f.rc, f.err
}

type plainUltraStore struct{}

func (plainUltraStore) NeedsReplyItems(context.Context, int64, string) ([]UltraActionItem, error) {
	return nil, nil
}

func (plainUltraStore) OpenPMSExceptions(context.Context, int64, string) ([]UltraActionItem, error) {
	return nil, nil
}

func (plainUltraStore) ChannelErrorCount(context.Context, int64) (int, error) { return 0, nil }

func TestLoadReceipt24hFailsSafe(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if got := loadReceipt24h(context.Background(), receiptFakeStore{err: errors.New("db down")}, 1, now); got.Total() != 0 {
		t.Fatalf("error path Total = %d, want 0", got.Total())
	}
	if got := loadReceipt24h(context.Background(), plainUltraStore{}, 1, now); got.Total() != 0 {
		t.Fatalf("store without receipt Total = %d, want 0", got.Total())
	}
	want := Receipt24h{LeonReplies: 4}
	if got := loadReceipt24h(context.Background(), receiptFakeStore{rc: want}, 1, now); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
