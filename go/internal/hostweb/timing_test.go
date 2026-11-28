package hostweb

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRequestTimingConcurrencyAndNilSafety(t *testing.T) {
	var nilRT *RequestTiming
	nilRT.AddShell(time.Millisecond)
	nilRT.AddRender(time.Millisecond)
	if got := nilRT.HeaderValue(10 * time.Millisecond); got != "app;dur=10.0" {
		t.Fatalf("nil HeaderValue = %q, want app;dur=10.0", got)
	}
	if s, r := nilRT.Breakdown(); s != 0 || r != 0 {
		t.Fatalf("nil Breakdown = %v, %v, want 0, 0", s, r)
	}

	ctx, rt := WithRequestTiming(context.Background())
	if got := TimingFromContext(ctx); got != rt {
		t.Fatal("TimingFromContext did not return attached RequestTiming")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rt.AddShell(time.Millisecond)
			rt.AddRender(500 * time.Microsecond)
			_ = rt.HeaderValue(20 * time.Millisecond)
			_, _ = rt.Breakdown()
		}()
	}
	wg.Wait()
	hv := rt.HeaderValue(25 * time.Millisecond)
	if !strings.Contains(hv, "app;dur=25.0") || !strings.Contains(hv, "shell;dur=8.0") || !strings.Contains(hv, "render;dur=4.0") {
		t.Fatalf("concurrent HeaderValue = %q", hv)
	}
}
