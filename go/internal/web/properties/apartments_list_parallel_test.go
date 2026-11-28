package properties

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPropertiesRunBounded(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	fns := make([]func(context.Context) error, 6)
	for i := range fns {
		fns[i] = func(ctx context.Context) error {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			inFlight.Add(-1)
			return nil
		}
	}
	if err := runBounded(context.Background(), 2, fns...); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if maxInFlight.Load() > 2 {
		t.Fatalf("exceeded concurrency limit 2: max=%d", maxInFlight.Load())
	}

	want := errors.New("fail")
	err := runBounded(context.Background(), 4,
		func(context.Context) error { return want },
		func(context.Context) error { return nil },
	)
	if !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
}

func TestGuestSlugsCurrentEmpty(t *testing.T) {
	got, err := guestSlugsCurrent(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("expected empty non-nil map, got %v", got)
	}
}
