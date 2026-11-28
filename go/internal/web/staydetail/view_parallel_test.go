package staydetail

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestStaydetailRunBounded(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	fns := make([]func(context.Context) error, 8)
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
	if err := runBounded(context.Background(), 4, fns...); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if maxInFlight.Load() > 4 {
		t.Fatalf("exceeded concurrency limit 4: max=%d", maxInFlight.Load())
	}

	want := errors.New("staydetail fail")
	err := runBounded(context.Background(), 4,
		func(context.Context) error { return want },
		func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	)
	if !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
}
