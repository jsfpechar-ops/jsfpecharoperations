package briefing

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFormatHeadlines(t *testing.T) {
	tests := []struct {
		name                                  string
		arrivals, critical, open, graduatable int
		wantEN, wantCS                        string
	}{
		{
			name: "critical", arrivals: 2, critical: 1, open: 3,
			wantEN: "1 critical issue(s) need attention (3 open total), 2 arrival(s) in the next 48h.",
			wantCS: "1 kritický problém vyžaduje pozornost (celkem 3 otevřených), 2 příjezdů v příštích 48 h.",
		},
		{
			name: "open non-critical", arrivals: 1, open: 4,
			wantEN: "No critical issues. 4 item(s) to review and 1 arrival(s) in the next 48h.",
			wantCS: "Žádné kritické problémy. 4 položek ke kontrole a 1 příjezdů v příštích 48 h.",
		},
		{
			name: "all clear with graduation", arrivals: 3, graduatable: 2,
			wantEN: "All clear — 3 arrival(s) in the next 48h and 2 property(ies) ready for Autopilot.",
			wantCS: "Vše v pořádku — 3 příjezdů v příštích 48 h a 2 ubytování připraveno na Autopilot.",
		},
		{
			name: "calm", arrivals: 0,
			wantEN: "All clear — 0 arrival(s) in the next 48h and 0 open exceptions.",
			wantCS: "Vše v pořádku — 0 příjezdů v příštích 48 h a 0 otevřených upozornění.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			en, cs := FormatHeadlines(tc.arrivals, tc.critical, tc.open, tc.graduatable)
			if en != tc.wantEN {
				t.Errorf("en = %q, want %q", en, tc.wantEN)
			}
			if cs != tc.wantCS {
				t.Errorf("cs = %q, want %q", cs, tc.wantCS)
			}
		})
	}
}

func TestBuildDailyBriefingGuards(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

	if _, err := BuildDailyBriefing(ctx, nil, 1, now); err == nil || !strings.Contains(err.Error(), "nil pool") {
		t.Errorf("nil pool: err = %v", err)
	}
	if _, err := BuildDailyBriefing(ctx, nil, 0, now); err == nil {
		t.Errorf("invalid owner with nil pool: expected error")
	}
	if _, err := BuildDailyBriefing(ctx, nil, -5, now); err == nil {
		t.Errorf("negative owner: expected error")
	}
}
